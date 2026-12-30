package strictproxy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"time"
	"wayfinder/internal/model"
)

type PairSpec = model.StrictPairPlan
type PairPath = model.StrictPairPath
type PairProbeKey struct {
	Device, Round, Node, Direction, Target string
	Config, Instance                       uint64
}
type PairEvidence struct {
	Key                                    PairProbeKey
	Sampled, Expires                       time.Time
	Expected, TCP, UDP                     netip.Addr
	DNSOK, HTTPSOK, FirewallOK, IdentityOK bool
}
type PairTuple struct {
	Address   netip.Addr
	Port      uint16
	Transport string
}
type PairRoute struct {
	Device, Business, DoH string
	Preflight             [2]string
	Firewall              [2]PairTuple
	Nodes                 [2]PairPath
	Generation            uint64
}
type PairStatus struct {
	Before, After, Active, Reason, Retest string
	Blocked                               bool
	BlockedSince, LeaseUntil              time.Time
	BlockedFor                            time.Duration
	PriorConnectionsMayBreak              bool
}

// A single trusted per-device backend controls one namespace. Revoke must revoke business
// forwarding before returning, including existing flows. Stop must tear down that instance.
// Prepare is not an authorization: it may only create the isolated probes + closed data plane.
// Select changes business and DoH atomically while still blocked. Flush proves old flows gone.
// Observe must attest current identity, inventory seal/generation, approved targets and actual
// path in this manager's new challenge, not reuse a UI report. Grant must enforce an expiring
// kernel-side cutoff (never just a process timer). Unknown cleanup is a hard failure.
type PairRuntime interface {
	Revoke(context.Context) error
	Stop(context.Context)
	Prepare(context.Context, PairRoute) error
	Observe(context.Context, PairProbeKey) (PairEvidence, error)
	Select(context.Context, PairRoute) error
	Flush(context.Context) error
	// Grant opens a closed gate after the full activation sequence only.
	Grant(context.Context, time.Time) error
	// Renew advances a live gate only by atomically comparing its current
	// cutoff to old and confirming old is still strictly future at commit.
	// It must not open a closed gate. Returning nil promises that comparison.
	Renew(ctx context.Context, old, until time.Time) error
}

const pairTick = 4 * time.Second
const pairTTL = 20 * time.Second

var errPair = errors.New("unverified fixed pair")

func public4(s string) (netip.Addr, bool) {
	ip, e := netip.ParseAddr(s)
	return ip, e == nil && ip.Is4() && ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !netip.MustParsePrefix("100.64.0.0/10").Contains(ip)
}
func validLabel(s string) bool {
	if len(s) == 0 || len(s) > 160 {
		return false
	}
	for _, r := range s {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}
func routePair(dev string, p PairSpec, leg int) (PairRoute, error) {
	var r PairRoute
	if (p.Failures != 0 && (p.Failures < 2 || p.Failures > 10)) ||
		(p.Recoveries != 0 && (p.Recoveries < 3 || p.Recoveries > 20)) ||
		(p.StableSeconds != 0 && (p.StableSeconds < 60 || p.StableSeconds > 3600)) {
		return r, errPair
	}
	if !validLabel(dev) || p.Version != 1 || p.Config == 0 || !validLabel(p.Target) || p.Primary.Node == p.Standby.Node || p.Primary.Seal == p.Standby.Seal || p.Primary.Server != p.Standby.Server || p.Primary.Protocol != "vless-reality" || p.Standby.Protocol != "hysteria2" || leg < 0 || leg > 1 {
		return r, errPair
	}
	if _, ok := public4(p.Expected); !ok {
		return r, errPair
	}
	server, ok := public4(p.Primary.Server)
	if !ok {
		return r, errPair
	}
	r = PairRoute{Device: dev, Nodes: [2]PairPath{p.Primary, p.Standby}, Generation: p.Config, Preflight: [2]string{p.Primary.Node, p.Standby.Node}}
	for i, v := range r.Nodes {
		h, e := hex.DecodeString(v.Seal)
		if !validLabel(v.Node) || v.Instance == 0 || v.Port == 0 || e != nil || len(h) != 32 || hex.EncodeToString(h) != v.Seal {
			return PairRoute{}, errPair
		}
		r.Firewall[i] = PairTuple{server, v.Port, [2]string{"tcp", "udp"}[i]}
	}
	r.Business = r.Nodes[leg].Node
	r.DoH = r.Business
	return r, nil
}

type PairController struct {
	mu                            sync.Mutex
	dev, epoch                    string
	seq                           uint64
	cfg                           PairSpec
	rt                            PairRuntime
	now                           func() time.Time
	status                        PairStatus
	leg, bad, stable              int
	first, lastRecovery, lastTick time.Time
	prepared, retired             bool
}

func NewPairController(dev string, p PairSpec, rt PairRuntime, now func() time.Time) (*PairController, error) {
	if _, e := routePair(dev, p, 0); e != nil || rt == nil || now == nil {
		return nil, errPair
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	c := &PairController{dev: dev, cfg: p, rt: rt, now: now, epoch: hex.EncodeToString(nonce[:])}
	c.status = PairStatus{Blocked: true, BlockedSince: now(), Reason: "new-instance"}
	return c, nil
}
func (c *PairController) view() PairStatus {
	s := c.status
	n := c.now()
	if !s.Blocked && !n.Before(s.LeaseUntil) {
		s.Before, s.After, s.Retest = s.Active, "", ""
		s.Blocked = true
		s.BlockedSince = s.LeaseUntil
		s.LeaseUntil = time.Time{}
		s.Reason = "lease-expired"
		s.Active = ""
	}
	if s.Blocked {
		s.BlockedFor = blockedDuration(n, s.BlockedSince)
	}
	return s
}
func (c *PairController) Status() PairStatus { c.mu.Lock(); defer c.mu.Unlock(); return c.view() }
func blockedDuration(now, since time.Time) time.Duration {
	if since.IsZero() || now.Before(since) {
		return 0
	}
	return now.Sub(since)
}
func (c *PairController) block(reason string) {
	if !c.status.Blocked {
		// Record the last granted path, never a candidate that was only
		// selected for a closed retest. Keep that retest if teardown follows.
		c.status.Before, c.status.After, c.status.Retest = c.status.Active, "", ""
		n := c.now()
		c.status.BlockedSince = n
		if !c.status.LeaseUntil.IsZero() && !n.Before(c.status.LeaseUntil) {
			c.status.BlockedSince = c.status.LeaseUntil
		}
		c.status.BlockedFor = 0
	}
	c.status.Blocked = true
	c.status.Active = ""
	c.status.LeaseUntil = time.Time{}
	c.status.Reason = reason
}
func (c *PairController) clearRecovery() {
	c.first = time.Time{}
	c.lastRecovery = time.Time{}
	c.stable = 0
}
func (c *PairController) teardown(ctx context.Context, reason string) {
	if c.retired {
		return
	}
	c.retired = true
	c.block(reason)
	cc, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	c.rt.Stop(cc)
	c.prepared = false
	c.clearRecovery()
	c.bad = 0
}

// A stopped runtime owns no reusable lease, process or approval. Only the
// manager may acquire a replacement through the full closed startup path.
func (c *PairController) isRetired() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.retired
}
func (c *PairController) Close(ctx context.Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.teardown(ctx, "stopped")
}
func (c *PairController) revoke(ctx context.Context, reason string) bool {
	c.block(reason)
	cc, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer cancel()
	if c.rt.Revoke(cc) != nil {
		c.teardown(ctx, "revoke-failed")
		return false
	}
	return true
}
func (c *PairController) observe(ctx context.Context, leg int, dir string) (time.Time, bool) {
	if ctx.Err() != nil {
		return time.Time{}, false
	}
	node := [2]PairPath{c.cfg.Primary, c.cfg.Standby}[leg]
	c.seq++
	if c.seq == 0 {
		return time.Time{}, false
	}
	k := PairProbeKey{c.dev, fmt.Sprintf("%s-%d", c.epoch, c.seq), node.Node, dir, c.cfg.Target, c.cfg.Config, node.Instance}
	start := c.now()
	v, e := c.rt.Observe(ctx, k)
	n := c.now()
	ip, _ := public4(c.cfg.Expected)
	return v.Expires, ctx.Err() == nil && e == nil && v.Key == k && !n.Before(start) && !v.Sampled.Before(start) && !v.Sampled.After(n) && v.Expires.After(n) && !v.Expires.After(v.Sampled.Add(pairTTL)) && v.Expected == ip && v.TCP == ip && v.UDP == ip && v.DNSOK && v.HTTPSOK && v.FirewallOK && v.IdentityOK
}
func (c *PairController) grant(ctx context.Context, until time.Time, leg int) bool {
	if !c.status.Blocked {
		c.teardown(ctx, "initial-grant-while-ready")
		return false
	}
	n := c.now()
	if until.After(n.Add(pairTTL)) {
		until = n.Add(pairTTL)
	}
	if ctx.Err() != nil || !until.After(n) || c.rt.Grant(ctx, until) != nil || ctx.Err() != nil || !c.now().Before(until) {
		c.teardown(ctx, "grant-failed")
		return false
	}
	if c.status.Blocked {
		c.status.BlockedFor = blockedDuration(c.now(), c.status.BlockedSince)
		c.status.BlockedSince = time.Time{}
	}
	c.status.Blocked = false
	c.status.LeaseUntil = until
	c.status.Active = [2]string{c.cfg.Primary.Node, c.cfg.Standby.Node}[leg]
	c.status.After = c.status.Active
	c.bad = 0
	return true
}

// expire preserves the actual old cutoff through block() and never promotes
// a sample that crossed it. A future Tick uses the full activation sequence.
func (c *PairController) expire(ctx context.Context) {
	c.clearRecovery()
	c.revoke(ctx, "lease-expired")
}
func (c *PairController) renew(ctx context.Context, old, until time.Time) bool {
	n := c.now()
	if !n.Before(old) {
		c.expire(ctx)
		return false
	}
	if until.After(n.Add(pairTTL)) {
		until = n.Add(pairTTL)
	}
	if c.status.Blocked || !old.Equal(c.status.LeaseUntil) || ctx.Err() != nil || !until.After(n) {
		c.teardown(ctx, "renew-denied")
		return false
	}
	e := c.rt.Renew(ctx, old, until)
	n = c.now()
	// The runtime must compare the old gate at commit. Separately refuse a
	// delayed reply that crosses the old cutoff, even if the runtime committed
	// while it was still valid; a retry is never treated as another renewal.
	if !n.Before(old) {
		c.expire(ctx)
		return false
	}
	if e != nil || ctx.Err() != nil || !n.Before(until) {
		c.teardown(ctx, "renew-failed")
		return false
	}
	c.status.LeaseUntil = until
	c.bad = 0
	return true
}

// activate always runs blocked, including initial activation and manual return.
func (c *PairController) activate(ctx context.Context, next int, reason string) {
	r, _ := routePair(c.dev, c.cfg, next)
	if !c.revoke(ctx, reason) {
		return
	}
	u, ok := c.observe(ctx, next, "preflight")
	if !ok {
		c.status.Reason = "preflight-denied"
		return
	}
	if ctx.Err() != nil || c.rt.Flush(ctx) != nil || ctx.Err() != nil || c.rt.Select(ctx, r) != nil || ctx.Err() != nil {
		c.teardown(ctx, "selection-or-cleanup-uncertain")
		return
	}
	c.status.PriorConnectionsMayBreak = true
	c.leg = next
	c.clearRecovery()
	v, ok := c.observe(ctx, next, "business")
	if !ok {
		c.status.Retest = "denied"
		c.teardown(ctx, "business-retest-denied")
		return
	}
	c.status.Retest = "passed"
	if u.Before(v) {
		v = u
	}
	if c.grant(ctx, v, next) {
		c.status.Reason = reason
	}
}

// Tick is invoked by manager reconciliation, never by diagnostic reports.
func (c *PairController) Tick(ctx context.Context, allowed bool) PairStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.retired {
		return c.view()
	}
	ctx, cancel := context.WithTimeout(ctx, pairTick)
	defer cancel()
	n := c.now()
	if !allowed || ctx.Err() != nil {
		if c.revoke(ctx, "not-authorized") {
			c.teardown(ctx, "not-authorized")
		}
		return c.view()
	}
	if !c.lastTick.IsZero() && n.Before(c.lastTick) {
		c.teardown(ctx, "clock-regressed")
		return c.view()
	}
	if !c.lastTick.IsZero() && n.Sub(c.lastTick) < pairTick {
		return c.view()
	}
	if !c.lastTick.IsZero() && n.Sub(c.lastTick) > pairTick*2 {
		c.clearRecovery()
	}
	c.lastTick = n
	if !c.status.Blocked && !n.Before(c.status.LeaseUntil) {
		if !c.revoke(ctx, "lease-expired") {
			return c.view()
		}
		c.clearRecovery()
	}
	if !c.prepared {
		r, _ := routePair(c.dev, c.cfg, c.leg)
		if !c.revoke(ctx, "initializing") {
			return c.view()
		}
		if c.rt.Prepare(ctx, r) != nil || ctx.Err() != nil {
			c.teardown(ctx, "prepare-failed")
			return c.view()
		}
		c.prepared = true
		c.activate(ctx, c.leg, "initial-verified")
		if c.status.Blocked && c.prepared {
			c.bad++
		}
		return c.view()
	}
	// A ready path is checked using the actual business egress. A blocked candidate
	// must pass activation again; a successful preflight alone never grants traffic.
	if c.status.Blocked {
		next := c.leg
		if c.bad >= 1 && c.leg == 0 {
			if _, ok := c.observe(ctx, 0, "preflight"); !ok {
				c.bad++
				if c.bad < max(2, int(c.cfg.Failures)) {
					c.status.Reason = "primary-failure-threshold"
					return c.view()
				}
				next = 1
			} else {
				c.bad = 0
			}
		}
		c.activate(ctx, next, "verified-after-block")
		if c.status.Blocked && c.prepared {
			c.bad++
		}
		return c.view()
	}
	old := c.status.LeaseUntil
	until, ok := c.observe(ctx, c.leg, "business")
	if !c.now().Before(old) {
		c.expire(ctx)
		return c.view()
	}
	if !ok {
		c.bad++
		c.clearRecovery()
		c.revoke(ctx, "health-denied")
		return c.view()
	}
	if !c.renew(ctx, old, until) {
		return c.view()
	}
	if c.leg == 1 && c.cfg.AutoReturn {
		_, good := c.observe(ctx, 0, "recovery")
		now := c.now()
		if !now.Before(c.status.LeaseUntil) {
			c.expire(ctx)
			return c.view()
		}
		if !good {
			c.clearRecovery()
		} else {
			if c.stable == 0 || now.Sub(c.lastRecovery) > pairTick*2 {
				c.first = now
				c.stable = 0
			}
			c.stable++
			c.lastRecovery = now
			if c.stable >= max(3, int(c.cfg.Recoveries)) && now.Sub(c.first) >= time.Duration(max(60, c.cfg.StableSeconds))*time.Second {
				c.activate(ctx, 0, "stable-primary")
			}
		}
	}
	return c.view()
}

// ReturnPrimary is local-owner only; a caller must hold the manager authorization
// /maintenance lock. Network reports cannot call this method.
func (c *PairController) ReturnPrimary(ctx context.Context, authorized bool) PairStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.retired {
		return c.view()
	}
	ctx, cancel := context.WithTimeout(ctx, pairTick)
	defer cancel()
	if !authorized || !c.prepared || ctx.Err() != nil {
		if c.revoke(ctx, "manual-denied") {
			c.teardown(ctx, "manual-denied")
		}
		return c.view()
	}
	c.activate(ctx, 0, "manual-primary")
	return c.view()
}
