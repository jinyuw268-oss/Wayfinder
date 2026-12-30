//go:build linux

package strictproxy

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"net/netip"
	"strings"
	"sync"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	dp "wayfinder/internal/strictpolicy/domainpolicy"
)

type terminalObserver struct {
	side   *domainQuerySocket
	mu     sync.Mutex
	cursor uint8
	ring   [256]terminalReceipt
	hits   [256]terminalHit
	closed bool
}
type terminalReceipt struct {
	hash [32]byte
	at   time.Time
}
type terminalHit struct {
	count uint64
	at    time.Time
}

// Count delivered real reject events only. The first N kernel rules are
// allow-list exceptions. Every following slot uses the same order as the
// compiler. IDs in the UI belong to the approved list, never the parser.
func (x *linuxInstance) snapshotHits(plan *dp.LocalPlan) *model.StrictDomainStats {
	if x == nil || !x.Alive() || plan == nil || x.terminalDNS == nil {
		return nil
	}
	r, ok := x.appliedDomain.(*linuxDomainChannel)
	if !ok || r == nil || plan.Version() == "" || r.expectation.version != plan.Version() || r.lifetime != x.done {
		return nil
	}
	o := x.terminalDNS
	o.mu.Lock()
	hits, closed := o.hits, o.closed
	o.mu.Unlock()
	if closed {
		return nil
	}
	return domainStats(plan, hits)
}

func domainStats(plan *dp.LocalPlan, hits [256]terminalHit) *model.StrictDomainStats {
	cfg := plan.KernelRules()
	if !cfg.Enabled || len(cfg.Rules) == 0 || len(cfg.Exceptions)+len(cfg.Rules) > len(hits) {
		return nil
	}
	stats := &model.StrictDomainStats{Hits: []model.StrictDomainHit{}}
	ordered := orderedDNSRules(plan)
	for i, hit := range hits {
		if hit.count == 0 {
			continue
		}
		slot := i - len(cfg.Exceptions)
		if slot < 0 || slot >= len(ordered) || hit.at.IsZero() {
			return nil
		}
		stats.Hits = append(stats.Hits, model.StrictDomainHit{RuleID: ordered[slot].number, Count: hit.count, LastHit: hit.at.UTC()})
		stats.Total = min(uint64(1<<53-1), stats.Total+hit.count)
	}
	return stats
}

func (o *terminalObserver) listen(address string) {
	defer func() { o.side.close(); o.mu.Lock(); o.closed = true; o.mu.Unlock() }()
	ip, e := netip.ParseAddr(address)
	if e != nil || !ip.Is4() {
		return
	}
	var buf [47]byte
	for {
		n, e := o.side.conn.Read(buf[:])
		if e != nil || n != 46 {
			return
		}
		if [4]byte(buf[:4]) != ip.As4() {
			continue
		}
		at := time.Unix(0, int64(binary.BigEndian.Uint64(buf[4:12]))).UTC()
		now := time.Now()
		id := binary.BigEndian.Uint16(buf[12:14])
		if at.After(now) || now.Sub(at) > 2*time.Minute || id > 256 {
			continue
		}
		o.mu.Lock()
		if id == 0 {
			o.ring[o.cursor] = terminalReceipt{[32]byte(buf[14:46]), at}
			o.cursor++
		} else {
			h := &o.hits[id-1]
			if h.count < 1<<53-1 {
				h.count++
			}
			if at.After(h.at) {
				h.at = at
			}
		}
		o.mu.Unlock()
	}
}

// ReadTerminalDNS requires the live admitted instance. The challenge is a
// random label on a locally approved zone. No raw QNames cross the channel.
func ReadTerminalDNS(ctx context.Context, device, name string, since time.Time) (time.Time, bool) {
	if ctx == nil || ctx.Err() != nil || !idPattern.MatchString(device) || since.IsZero() || len(name) < 34 || len(name) > 253 || name[32] != '.' || strings.Trim(name[:32], "0123456789abcdef") != "" {
		return time.Time{}, false
	}
	service, e := ports.Use[service](ctx)
	m, ok := service.(*manager)
	if e != nil || !ok || m == nil {
		return time.Time{}, false
	}
	digest := sha256.Sum256([]byte(strings.ToLower(name)))
	var found time.Time
	rt := &CheckRuntime{}
	e = rt.withManagerState(ctx, m, device, func(d model.StrictDevice, _, _ uint64, v *observed) error {
		now := m.now()
		if now.Before(since) || now.Sub(since) > 2*time.Minute || v.view.State != model.StrictReady || !v.view.ResidentGuard || !now.Before(v.lease) || v.fieldGeneration == 0 {
			return errCheckBinding
		}
		x, _ := v.session.(*linuxInstance)
		if v.pair != nil {
			x = businessInstance(v, d, now)
		}
		if x == nil || x.terminalDNS == nil {
			return errCheckBinding
		}
		o := x.terminalDNS
		o.mu.Lock()
		defer o.mu.Unlock()
		if o.closed {
			return errCheckBinding
		}
		for _, row := range o.ring {
			if row.hash == digest && !row.at.Before(since) && !row.at.After(now) && row.at.After(found) {
				found = row.at
			}
		}
		return nil
	})
	if e != nil || found.IsZero() {
		return time.Time{}, false
	}
	return found, true
}
