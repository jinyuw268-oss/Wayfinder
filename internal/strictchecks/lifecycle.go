package strictchecks

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

const (
	MaxConcurrent = 8
	maxStored     = 32
)

var (
	ErrDenied = errors.New("strict check unavailable")
	ErrBusy   = errors.New("strict check concurrency limit reached")
	// Lease changes invalidate both reviews and measurements. Each reason
	// also matches ErrDenied.
	ErrLeaseRevoked     = fmt.Errorf("%w: lease withdrawn after a failed health check", ErrDenied)
	ErrLeaseUnconfirmed = fmt.Errorf("%w: lease withdrawn", ErrDenied)
	ErrLeaseReplaced    = fmt.Errorf("%w: lease generation changed", ErrDenied)
)

// Binding never appears in an import or export. It must be produced by
// the local panel's authenticated same-origin service and live runtime.
type Binding struct {
	Principal, Device, ActiveNode string
	Config, Instance              uint64
	// Zero means no independent lease evidence; never enables correlation.
	LeaseGeneration uint64
}

// Gate invokes use at most once synchronously, pinned to the authenticated
// principal, current configuration, active node and live instance. It must
// deny unauthorized callers before invoking use. No real Gate is mounted
// by this package. The caller must not perform network I/O while pinned.
type Gate interface {
	PinLocal(context.Context, string, func(Binding) error) error
}

type State string

const (
	Pending   State = "pending"
	Completed State = "completed"
	Cancelled State = "cancelled"
)

// Run contains only public round metadata, not a credential. The independent
// Worker value allows a local asynchronous worker to finish exactly this job.
type Run struct {
	RunID       string      `json:"runId"`
	TargetID    string      `json:"targetId"`
	StartedAt   string      `json:"startedAt"`
	Deadline    string      `json:"deadline"`
	Environment Environment `json:"environment"`
}

type Worker struct{ record *record }

type View struct {
	Run                         Run
	State                       State
	NetworkVerdict              Status
	TerminalCorrelated          bool
	Gateway, Terminal, External *Report
}

type record struct {
	run                           Run
	owner                         Binding
	start, end, deadline          time.Time
	state                         State
	gateway, terminal, external   *Report
	pairRetired                   bool
	connectivityConflict          bool
	protectedPairConfirmed        bool
	protectedPairUnavailable      bool
	ingressEpoch, terminalIngress *IngressEpoch
	exchange                      FieldExchange
	exchangeArmed                 bool
	terminalHash                  [sha256.Size]byte
	domain                        *domainRoundProjection
	cancel                        context.CancelFunc
	ctx                           context.Context
}

// Coordinator is in-memory only. The zero value denies operations.
type Coordinator struct {
	mu       sync.Mutex
	gate     Gate
	now      func() time.Time
	byDevice map[string]*record
}

func NewCoordinator(gate Gate) *Coordinator {
	return newCoordinator(gate, time.Now)
}

func newCoordinator(gate Gate, clock func() time.Time) *Coordinator {
	return &Coordinator{gate: gate, now: clock, byDevice: map[string]*record{}}
}

func (c *Coordinator) authorized(ctx context.Context, device string, fn func(Binding) error) error {
	if c == nil {
		return ErrDenied
	}
	return c.authorizedWith(ctx, device, c.gate, fn)
}
func (c *Coordinator) authorizedWith(ctx context.Context, device string, gate Gate, fn func(Binding) error) error {
	if c == nil || c.gate == nil || ctx == nil || ctx.Err() != nil || device == "" || len(device) > 200 {
		return ErrDenied
	}
	called := false
	result := gate.PinLocal(ctx, device, func(b Binding) error {
		if called {
			return ErrDenied
		}
		called = true
		if ctx.Err() != nil || b.Device != device || b.Principal == "" || len(b.Principal) > 200 ||
			b.ActiveNode == "" || len(b.ActiveNode) > 200 || b.Config == 0 || b.Instance == 0 {
			return ErrDenied
		}
		return fn(b)
	})
	if !called {
		return ErrDenied
	}
	return result
}

func (r *record) invalidate() {
	r.cancel()
	r.gateway = nil
	r.terminal = nil
	r.terminalHash = [sha256.Size]byte{}
	r.terminalIngress = nil
	r.external = nil
}

func (c *Coordinator) sweep(now time.Time) {
	for device, r := range c.byDevice {
		freshFrom := r.start
		if !r.end.IsZero() {
			freshFrom = r.end
		}
		expired := !now.Before(freshFrom.Add(Freshness)) || now.Before(r.start)
		if r.state == Pending && (!now.Before(r.deadline) || r.ctx.Err() != nil) {
			r.state = Cancelled
			r.end = now
			r.invalidate()
		}
		if expired {
			r.invalidate()
			delete(c.byDevice, device)
		}
	}
}

func validEnvironment(e Environment) bool { return e == Field || e == Synthetic }
func stamp(t time.Time) string            { return t.UTC().Format(time.RFC3339Nano) }

func (c *Coordinator) Start(ctx context.Context, device string, env Environment) (Run, *Worker, context.Context, error) {
	return c.StartScoped(ctx, device, env, nil)
}

// StartScoped runs a trusted, memory-only admission check on the exact
// pinned binding before creating a job or contacting an observer.
func (c *Coordinator) StartScoped(ctx context.Context, device string, env Environment, admit func(Binding) bool) (Run, *Worker, context.Context, error) {
	if !validEnvironment(env) {
		return Run{}, nil, nil, ErrInvalid
	}
	var run Run
	var worker *Worker
	var background context.Context
	if c == nil || c.gate == nil {
		return Run{}, nil, nil, ErrDenied
	}
	if env == Field {
		if admit != nil {
			if err := c.gate.PinLocal(ctx, device, func(b Binding) error {
				if !admit(b) {
					return ErrDenied
				}
				return nil
			}); err != nil {
				return Run{}, nil, nil, ErrDenied
			}
		}
		c.RefreshFieldIngress(ctx, device)
	}
	var e RoundEvidence
	gate := c.gate
	if src, ok := gate.(EvidenceGate); ok && env == Field {
		gate = evidenceReadGate{src, "", &e}
	}
	err := c.authorizedWith(ctx, device, gate, func(b Binding) error {
		if admit != nil && !admit(b) {
			return ErrDenied
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		now := c.now().UTC()
		c.sweep(now)
		if old := c.byDevice[device]; old != nil && old.state == Pending && old.owner.Config == b.Config && old.owner.Instance == b.Instance && old.owner.ActiveNode == b.ActiveNode && old.owner.LeaseGeneration == b.LeaseGeneration {
			return ErrBusy
		}
		active := 0
		for _, r := range c.byDevice {
			if r.state == Pending && r.owner.Device != device {
				active++
			}
		}
		if active >= MaxConcurrent {
			return ErrBusy
		}
		if old := c.byDevice[device]; old != nil {
			old.invalidate()
			delete(c.byDevice, device)
		}
		if len(c.byDevice) >= maxStored {
			var oldest *record
			for _, r := range c.byDevice {
				if r.state != Pending && (oldest == nil || r.start.Before(oldest.start)) {
					oldest = r
				}
			}
			if oldest == nil {
				return ErrBusy
			}
			oldest.invalidate()
			delete(c.byDevice, oldest.owner.Device)
		}
		var a [24]byte
		var z [16]byte
		if _, e := rand.Read(a[:]); e != nil {
			return ErrDenied
		}
		if _, e := rand.Read(z[:]); e != nil {
			return ErrDenied
		}
		deadline := now.Add(MaxWindow)
		var cancel context.CancelFunc
		background, cancel = context.WithTimeout(context.Background(), MaxWindow)
		run = Run{RunID: base64.RawURLEncoding.EncodeToString(a[:]), TargetID: hex.EncodeToString(z[:]), StartedAt: stamp(now), Deadline: stamp(deadline), Environment: env}
		r := &record{run: run, owner: b, start: now, deadline: deadline, state: Pending, cancel: cancel, ctx: background, ingressEpoch: e.LiveIngressEpoch}
		c.byDevice[device] = r
		worker = &Worker{record: r}
		return nil
	})
	if err != nil {
		return Run{}, nil, nil, err
	}
	return run, worker, background, nil
}

func (c *Coordinator) withRun(ctx context.Context, device, id string, fn func(*record, time.Time) error) error {
	if c == nil {
		return ErrDenied
	}
	return c.withRunVia(ctx, device, id, c.gate, fn)
}
func (c *Coordinator) withRunVia(ctx context.Context, device, id string, gate Gate, fn func(*record, time.Time) error) error {
	if !runID.MatchString(id) {
		return ErrDenied
	}
	return c.authorizedWith(ctx, device, gate, func(b Binding) error {
		c.mu.Lock()
		defer c.mu.Unlock()
		now := c.now().UTC()
		c.sweep(now)
		r := c.byDevice[device]
		if r == nil || r.run.RunID != id || r.owner.Principal != b.Principal {
			return ErrDenied
		}
		if r.owner != b {
			r.invalidate()
			delete(c.byDevice, device)
			return ErrDenied
		}
		return fn(r, now)
	})
}

func copyReport(p *Report) *Report {
	if p == nil {
		return nil
	}
	r := *p
	r.Observations = make([]Observation, len(p.Observations))
	copy(r.Observations, p.Observations)
	for i := range r.Observations {
		o := &r.Observations[i]
		o.Observed = append(json.RawMessage(nil), o.Observed...)
		o.Expected = append(json.RawMessage(nil), o.Expected...)
	}
	return &r
}

// Complete accepts observations only from a distinct local worker, never
// from a browser or from an imported file. Call after network probes end.
func (c *Coordinator) Complete(ctx context.Context, device, id string, w *Worker, observations []Observation) error {
	return c.completeRound(ctx, device, id, w, observations, nil)
}
func (c *Coordinator) completeRound(ctx context.Context, device, id string, w *Worker, observations []Observation, domain *domainRoundProjection) error {
	return c.withRun(ctx, device, id, func(r *record, now time.Time) error {
		if w == nil || w.record != r || r.state != Pending || r.ctx.Err() != nil || !now.Before(r.deadline) || !withinReportBudget(observations, profileGateway) {
			return ErrDenied
		}
		report := Report{Format: Format, Version: Version, RunID: r.run.RunID, TargetID: r.run.TargetID, StartedAt: r.run.StartedAt, CompletedAt: stamp(now), Environment: r.run.Environment, Observations: observations}
		if _, _, e := validate(report, profileGateway); e != nil {
			return e
		}
		r.gateway = copyReport(&report)
		r.domain = domain
		r.state = Completed
		r.end = now
		r.cancel()
		return nil
	})
}

// Cancel invalidates all partial observations and wakes the scoped worker.
func (c *Coordinator) Cancel(ctx context.Context, device, id string) error {
	return c.withRun(ctx, device, id, func(r *record, now time.Time) error {
		if r.state != Pending {
			return ErrDenied
		}
		r.state = Cancelled
		r.end = now
		r.invalidate()
		return nil
	})
}

// Invalidate cancels only the exact local run when the caller already has its
// opaque worker handle. It gives the future runtime a safe notification seam
// for pause/switch/reconfigure; callers cannot invalidate by reported IDs.
func (c *Coordinator) Invalidate(w *Worker) {
	if c == nil || w == nil || w.record == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	r := w.record
	if c.byDevice[r.owner.Device] == r {
		r.invalidate()
		delete(c.byDevice, r.owner.Device)
	}
}

func (c *Coordinator) importReport(ctx context.Context, device, id string, in io.Reader, p profile, scope *ReceiptScope) error {
	// Read streams outside the owner pin. All import size and shape checks
	// are also performed before the fast recheck of live scope mutates state.
	if e := c.withRun(ctx, device, id, func(r *record, _ time.Time) error {
		if r.state == Cancelled {
			return ErrDenied
		}
		return nil
	}); e != nil {
		return e
	}
	if in == nil {
		return ErrInvalid
	}
	digest := sha256.New()
	data, e := parse(io.TeeReader(in, digest), p)
	if e != nil {
		return e
	}
	gate := c.gate
	var evidence RoundEvidence
	if scope != nil {
		src, ok := gate.(EvidenceGate)
		if !ok {
			return ErrDenied
		}
		gate = evidenceReadGate{src, id, &evidence}
	}
	return c.withRunVia(ctx, device, id, gate, func(r *record, now time.Time) error {
		if scope != nil && (!evidence.IngressTracked || scope.IngressEpoch == nil ||
			r.ingressEpoch != scope.IngressEpoch || evidence.LiveIngressEpoch != scope.IngressEpoch || !now.Before(evidence.LiveIngressUntil) ||
			evidence.FileScope != *scope || scope.Owner != r.owner || scope.Run != r.run ||
			evidence.ReportSHA256 != [sha256.Size]byte(digest.Sum(nil))) {
			return ErrDenied
		}
		if r.state == Cancelled || data.RunID != id || data.TargetID != r.run.TargetID || data.Environment != r.run.Environment {
			return ErrDenied
		}
		start, end, e := validate(data, p)
		if e != nil || start.Before(r.start) || end.After(r.deadline) || end.After(now) {
			return ErrDenied
		}
		if p == profileTerminal {
			if r.terminal != nil {
				return ErrDenied
			}
			r.terminal = copyReport(&data)
			copy(r.terminalHash[:], digest.Sum(nil))
			if scope != nil {
				r.terminalIngress = scope.IngressEpoch
			}
		} else {
			if r.external != nil {
				return ErrDenied
			}
			r.external = copyReport(&data)
		}
		return nil
	})
}

// ImportTerminal preserves semantic non-correlation. File fields, even
// matched to this round, are never proof of the endpoint identity.
func (c *Coordinator) ImportTerminal(ctx context.Context, device, id string, in io.Reader) error {
	return c.importReport(ctx, device, id, in, profileTerminal, nil)
}

// ImportIngressTerminal accepts a protected intake only if its raw bytes,
// exact scope, and original ingress remain current under the final read pin.
func (c *Coordinator) ImportIngressTerminal(ctx context.Context, device, id string, scope ReceiptScope, in io.Reader) error {
	return c.importReport(ctx, device, id, in, profileTerminal, &scope)
}

func (c *Coordinator) ImportManual(ctx context.Context, device, id string, in io.Reader) error {
	return c.importReport(ctx, device, id, in, profileManual, nil)
}

func (c *Coordinator) Read(ctx context.Context, device, id string) (View, error) {
	if c == nil {
		return View{}, ErrDenied
	}
	var e RoundEvidence
	gate := c.gate
	src, paired := gate.(EvidenceGate)
	if paired {
		gate = evidenceReadGate{src, id, &e}
	}
	var round *record
	var domain *domainRoundProjection
	var domainView View
	if err := c.withRunVia(ctx, device, id, gate, func(r *record, now time.Time) error {
		round, domain = r, r.domain
		if paired {
			// Observe retirement before leaving this pin; a later renewal
			// must not erase an already observed revocation or expiry.
			_ = sameRound(r, now, e)
		}
		if domain != nil {
			domainView.Gateway = copyReport(r.gateway)
		}
		return nil
	}); err != nil {
		return View{}, err
	}
	if err := c.refreshDomainRead(ctx, domain, &domainView); err != nil {
		return View{}, err
	}

	var v View
	// Re-pin after the independent read. Domain I/O never happens under
	// this pin. A concurrently finished pending round uses the next read;
	// its domain evidence wasn't what this read independently rechecked.
	if err := c.withRunVia(ctx, device, id, gate, func(r *record, now time.Time) error {
		if r != round || r.domain != domain {
			return ErrDenied
		}
		v = View{Run: r.run, State: r.state, NetworkVerdict: Unverified,
			TerminalCorrelated: paired && sameRound(r, now, e),
			Terminal:           copyReport(r.terminal), External: copyReport(r.external)}
		if domainView.Gateway != nil {
			// This is already a deep copy from the first pin, with the
			// independent read applied before the second pin.
			v.Gateway = domainView.Gateway
		} else {
			v.Gateway = copyReport(r.gateway)
		}
		// A terminal may use a handoff only after the initial fixed probe has
		// finished. Keep that probe's real times. Extend only this presentation
		// to a subsequently verified protected path, never to the read time.
		present := r
		if v.TerminalCorrelated && r.run.Environment == Field && v.Gateway != nil && e.IngressTracked &&
			e.Path.Scope == e.GatewayScope && e.Path.Sampled.After(r.end) && !e.Path.Sampled.After(e.EndpointSeen) &&
			!e.EndpointSeen.After(e.ReportBound) && !e.ReportBound.After(now) && e.ReportBound.Before(r.deadline) {
			copy := *r
			copy.end = e.Path.Sampled
			present = &copy
			v.Gateway.CompletedAt = stamp(e.Path.Sampled)
		}
		v.NetworkVerdict = networkVerdict(present, now, e, paired, v.TerminalCorrelated, v.Gateway)
		if v.TerminalCorrelated && r.run.Environment == Field && v.Gateway != nil && currentPathWitness(present, e) {
			for _, f := range []struct {
				id    string
				value PathFact
			}{{"gateway.dns.doh_via_expected_path", e.Path.DoHViaExpected}, {"gateway.dns.first_hop_approved", e.Path.FirstHopApproved}, {"gateway.dns.cache_interference", e.Path.CacheInterference},
				{ipv6BlockRow, e.Path.IPv6Drop}} {
				if f.value != PathYes && f.value != PathNo {
					continue
				}
				value, _ := json.Marshal(f.value == PathYes)
				row := Observation{ID: f.id, Source: GatewayMeasured, Status: Observed, Reason: "probe_observed", ObservedAt: stamp(e.Path.Sampled), Observed: value}
				if f.id == ipv6BlockRow {
					// Installed rules are a check of the block; their absence
					// contradicts the required policy.
					row.Status, row.Reason = Passed, "check_confirmed"
					if f.value == PathNo {
						row.Status, row.Reason, row.Expected = Failed, "mismatch", json.RawMessage("true")
					}
				}
				replaced := false
				for i, old := range v.Gateway.Observations {
					if old.ID == row.ID {
						// Do not let a newer green projection erase a
						// recorded contradictory gateway row.
						if old.Status != Failed {
							v.Gateway.Observations[i] = row
						}
						replaced = true
						break
					}
				}
				if !replaced && withinReservedBudget(v.Gateway.Observations, profileGateway, 1) {
					v.Gateway.Observations = append(v.Gateway.Observations, row)
				}
			}
		}
		return nil
	}); err != nil {
		return View{}, err
	}
	return v, nil
}
