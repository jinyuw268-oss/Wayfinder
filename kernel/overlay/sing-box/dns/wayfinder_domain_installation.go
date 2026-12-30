package dns

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"reflect"

	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	R "github.com/sagernet/sing-box/route/rule"
	singJSON "github.com/sagernet/sing/common/json"
	"io"
)

type domainReadbackRule struct {
	Inbound     []string `json:"inbound"`
	Domain      []string `json:"domain,omitempty"`
	DomainRegex []string `json:"domain_regex,omitempty"`
	Action      string   `json:"action"`
	Server      string   `json:"server,omitempty"`
}

// Limit the readback protocol to the exact single-domain grammar used by the
// managed builder. Pinned diagnostic String methods truncate longer lists;
// rejecting everything outside this grammar is part of the digest contract.
func wayfinderCompiledDomainDigest(ctx context.Context, opts []option.DNSRule, live []adapter.DNSRule) ([32]byte, bool) {
	var empty [32]byte
	if len(opts) == 0 || len(opts) > 256 || len(opts) != len(live) {
		return empty, false
	}
	h := sha256.New()
	h.Write([]byte("wayfinder-compiled-dns-v1\x00"))
	for i, o := range opts {
		if o.Type != C.RuleTypeDefault {
			return empty, false
		}
		v := o.DefaultOptions
		if len(v.Inbound) != 1 || v.Inbound[0] != "device-in" || len(v.Domain)+len(v.DomainRegex) != 1 ||
			!(v.Action == "reject" || v.Action == "route" && len(v.Domain) == 1 && v.RouteOptions.Server == "wfs-dns") {
			return empty, false
		}
		canonical := domainReadbackRule{Inbound: v.Inbound, Domain: v.Domain, DomainRegex: v.DomainRegex, Action: v.Action, Server: v.RouteOptions.Server}
		b, e := json.Marshal(canonical)
		if e != nil {
			return empty, false
		}
		parsed, e := singJSON.UnmarshalExtendedContext[option.DNSRule](ctx, b)
		if e != nil || !reflect.DeepEqual(parsed, o) {
			return empty, false
		}
		expected, e := R.NewDNSRule(ctx, log.NewNOPFactory().Logger(), parsed, true, false)
		if e != nil {
			return empty, false
		}
		a, ok := live[i].(*R.DefaultDNSRule)
		if !ok || a.Action() == nil || expected.Action() == nil || a.String() != expected.String() ||
			a.Action().Type() != expected.Action().Type() || a.Action().String() != expected.Action().String() ||
			a.WithAddressLimit() || a.Race() || a.MatchResponseAnonymous() || a.MatchResponseTag() != "" {
			return empty, false
		}
		// Hash the actual selected compiled object's description and action,
		// in order, with a fixed length framing, never emit either string.
		for _, piece := range []string{a.String(), a.Action().Type(), a.Action().String()} {
			binary.Write(h, binary.BigEndian, uint32(len(piece)))
			h.Write([]byte(piece))
		}
	}
	copy(empty[:], h.Sum(nil))
	return empty, true
}

const wayfinderDomainFrameSize = 45

type wayfinderDomainReporter struct {
	observer interface {
		start(*Router)
		close()
	}
	stream  io.WriteCloser
	salt    [32]byte
	epoch   uint64
	digest  [32]byte
	applied bool
}

var wayfinderOpenDomainReport = func() *wayfinderDomainReporter { return nil }

func (r *wayfinderDomainReporter) frame(kind byte) {
	if r == nil || r.stream == nil {
		return
	}
	var b [wayfinderDomainFrameSize]byte
	copy(b[:4], "WFD1")
	b[4] = kind
	binary.BigEndian.PutUint64(b[5:13], r.epoch)
	if kind != 0 {
		mac := hmac.New(sha256.New, r.salt[:])
		mac.Write(r.digest[:])
		copy(b[13:], mac.Sum(nil))
	}
	if n, e := r.stream.Write(b[:]); e != nil || n != len(b) {
		r.close()
	}
}
func (r *wayfinderDomainReporter) begin() {
	if r == nil || r.stream == nil {
		return
	}
	r.applied = false
	if r.epoch != 0 && r.observer != nil {
		r.observer.close()
		r.observer = nil
	}
	r.epoch++
	if r.epoch == 0 {
		r.close()
		return
	}
	r.frame(0)
}
func (r *wayfinderDomainReporter) commit(ctx context.Context, opts []option.DNSRule, rules []adapter.DNSRule) {
	if r == nil || r.stream == nil || r.epoch == 0 {
		return
	}
	digest, ok := wayfinderCompiledDomainDigest(ctx, opts, rules)
	if !ok {
		r.close()
		return
	}
	r.digest = digest
	r.applied = true
	r.frame(1)
}
func (r *wayfinderDomainReporter) healthy(router *Router) {
	if r != nil && r.applied {
		r.frame(2)
		if r.stream != nil && r.observer != nil && r.epoch == 1 {
			r.observer.start(router)
		}
	}
}
func (r *wayfinderDomainReporter) close() {
	if r != nil && r.stream != nil {
		if r.observer != nil {
			r.observer.close()
			r.observer = nil
		}
		r.applied = false
		_ = r.stream.Close()
		r.stream = nil
	}
}
