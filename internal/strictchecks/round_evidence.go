package strictchecks

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"time"
)

// IngressEpoch is a process-local identity, never a value decoded from a
// client or report. Its address remains unique while any old scope holds it.
type IngressEpoch struct{ _ byte }

// ReceiptScope is in-process evidence, never an upload or an authentication
// token. The two observers independently bind their receipts to the same
// private exchange, protected ingress, operator, target and run.
type ReceiptScope struct {
	Owner        Binding
	Run          Run
	Ingress      [16]byte
	IngressEpoch *IngressEpoch `json:"-"`
	Exchange     [32]byte
}

// RoundEvidence is provided under the authenticated runtime's read pin. The
// gateway attests the protected ingress, the controlled endpoint independently
// attests the exchange, and its trusted report binder attests the exact file
// bytes (not a digest supplied by the uploader). All times are gateway-local.
// PathFact must be provided by the protected observer; its zero value is unknown.
type PathFact uint8

const (
	PathUnknown PathFact = iota
	PathYes
	PathNo
)

type PathWitness struct {
	Scope                                               ReceiptScope
	Sampled                                             time.Time
	DoHViaExpected, FirstHopApproved, CacheInterference PathFact
	IPv6Policy                                          IPv6Expectation `json:"-"`
	// IPv6Drop is the gateway's reading of the device's installed IPv6 drop
	// rules; PathNo means a required block is missing.
	IPv6Drop PathFact `json:"-"`
}

type RoundEvidence struct {
	Path                                           PathWitness
	LiveIngress                                    [16]byte
	LiveIngressEpoch                               *IngressEpoch
	LiveIngressUntil                               time.Time
	ReceiptConflict                                bool
	IngressTracked                                 bool
	LeaseUntil                                     time.Time
	Issued, GatewaySeen, EndpointSeen, ReportBound time.Time
	GatewayScope, EndpointScope, FileScope         ReceiptScope
	// RetiredFileScope is a positive, explicitly scoped retirement from the
	// registered private intake. Missing FileScope is never this signal.
	RetiredFileScope ReceiptScope `json:"-"`
	ReportSHA256     [sha256.Size]byte
}

// EvidenceGate is optional. PinRound must satisfy Gate's authorization and
// lifetime contract, additionally pinning the sampled lease, binding and local
// witnesses throughout use. No I/O is performed under that pin. Implementers
// must advance Binding.LeaseGeneration on loss/reacquisition; preserving the
// same number across a lost lease violates the contract. No transport, HTTP
// request, terminal import or external address can supply these parameters.
type EvidenceGate interface {
	Gate
	PinRound(context.Context, string, string, func(Binding, RoundEvidence) error) error
}

type evidenceReadGate struct {
	source   EvidenceGate
	id       string
	evidence *RoundEvidence
}

func (g evidenceReadGate) PinLocal(ctx context.Context, device string, use func(Binding) error) error {
	return g.source.PinRound(ctx, device, g.id, func(b Binding, e RoundEvidence) error {
		*g.evidence = e
		return use(b)
	})
}

func (r *record) retireProtectedPair() {
	r.pairRetired = true
	r.clearProtectedTerminal()
}

func (r *record) clearProtectedTerminal() {
	if r.terminalIngress != nil {
		r.terminal = nil
		r.terminalHash = [sha256.Size]byte{}
		r.terminalIngress = nil
	}
}

func sameRound(r *record, now time.Time, e RoundEvidence) (correlated bool) {
	defer func() {
		if !r.exchangeArmed {
			return
		}
		if correlated && e.IngressTracked && r.terminalIngress != nil {
			r.protectedPairConfirmed = true
		} else if r.protectedPairConfirmed {
			// A missing source may still arrive before the first actual
			// association. After an association, an observed withdrawal
			// cannot be reversed by replaying the same receipt objects.
			r.retireProtectedPair()
			correlated = false
		}
	}()
	// Once an otherwise pinned source reports actual expiry, a later extension
	// of that same epoch must not restore old paired evidence.
	if !e.LeaseUntil.IsZero() && !now.Before(e.LeaseUntil) {
		r.retireProtectedPair()
	}
	if e.IngressTracked {
		switch {
		case r.ingressEpoch == nil:
			// This run never had an independent intake to bind. It
			// cannot correlate a file, even if one arrives later;
			// it has not, however, lost an existing gateway binding.
			r.protectedPairUnavailable = true
		case r.ingressEpoch != e.LiveIngressEpoch || !now.Before(e.LiveIngressUntil):
			r.retireProtectedPair()
		}
	}
	if r.exchangeArmed && r.exchange.Scope == e.RetiredFileScope {
		// The authenticated file stopped being available, not its
		// independently observed path. Keep the file unavailable for
		// this round without retiring the whole protected ingress.
		r.protectedPairUnavailable = true
		r.protectedPairConfirmed = false
	}
	if e.ReceiptConflict {
		r.retireProtectedPair()
		return false
	}
	if r.exchangeArmed && !now.Before(r.deadline) {
		r.retireProtectedPair()
		return false
	}
	if r.protectedPairUnavailable {
		r.clearProtectedTerminal()
		return false
	}
	if r.exchangeArmed && (e.GatewayScope != r.exchange.Scope || e.EndpointScope != r.exchange.Scope || e.FileScope != r.exchange.Scope) {
		return false
	}
	if e.IngressTracked && (e.GatewayScope.IngressEpoch != e.LiveIngressEpoch || r.terminalIngress != e.LiveIngressEpoch) {
		return false
	}
	if r.pairRetired || r.protectedPairUnavailable || r.state != Completed || r.gateway == nil || r.terminal == nil || r.owner.LeaseGeneration == 0 ||
		r.terminalHash == ([sha256.Size]byte{}) || r.terminalHash != e.ReportSHA256 ||
		e.LiveIngress == ([16]byte{}) || e.GatewayScope.Exchange == ([32]byte{}) ||
		e.GatewayScope != e.EndpointScope || e.GatewayScope != e.FileScope ||
		e.GatewayScope.Owner != r.owner || e.GatewayScope.Run != r.run || e.GatewayScope.Ingress != e.LiveIngress ||
		!now.Before(e.LeaseUntil) || !now.Before(r.start.Add(Freshness)) {
		return false
	}
	end, ok := utcTime(r.terminal.CompletedAt)
	return ok && !e.Issued.Before(r.start) && !e.GatewaySeen.Before(e.Issued) &&
		!e.EndpointSeen.Before(e.GatewaySeen) && !e.ReportBound.Before(e.EndpointSeen) &&
		!e.ReportBound.Before(end) && !e.ReportBound.After(now) && e.ReportBound.Before(r.deadline) &&
		!r.end.Before(e.GatewaySeen)
}

// FieldExchange is a worker-issued, process-local challenge. It is passed only
// to the explicitly configured protected gateway, never rendered in a View or
// parsed from a request, terminal report or observer payload.
type FieldExchange struct {
	Scope  ReceiptScope
	Issued time.Time
	Target string
}

type fieldIngressPreparer interface {
	PrepareField(context.Context, string)
}

// RefreshFieldIngress allows the configured trusted source to withdraw or
// refresh an ingress before a round/read. It must not run under coordinator
// locks or while a runtime/session/evidence read pin is held.
func (c *Coordinator) RefreshFieldIngress(ctx context.Context, device string) {
	if c == nil || ctx == nil || ctx.Err() != nil {
		return
	}
	if p, ok := c.gate.(fieldIngressPreparer); ok {
		p.PrepareField(ctx, device)
	}
}

func (c *Coordinator) ArmFieldExchange(ctx context.Context, device, id string, w *Worker, target string, arm func(FieldExchange) bool) {
	if c == nil || ctx == nil || ctx.Err() != nil || target == "" || len(target) > 96 || w == nil || arm == nil {
		return
	}
	g, ok := c.gate.(EvidenceGate)
	if !ok {
		return
	}
	var e RoundEvidence
	var x FieldExchange
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil || nonce == ([32]byte{}) {
		return
	}
	pin := evidenceReadGate{g, id, &e}
	if err := c.withRunVia(ctx, device, id, pin, func(r *record, now time.Time) error {
		if w.record != r || r.run.Environment != Field || r.state != Pending || r.ctx.Err() != nil ||
			r.exchange.Scope.Exchange != ([32]byte{}) || r.pairRetired ||
			!e.IngressTracked || r.ingressEpoch == nil || r.ingressEpoch != e.LiveIngressEpoch ||
			!now.Before(e.LiveIngressUntil) || !now.Before(e.LeaseUntil) || e.LiveIngress == ([16]byte{}) {
			return ErrDenied
		}
		x = FieldExchange{ReceiptScope{Owner: r.owner, Run: r.run, Ingress: e.LiveIngress, IngressEpoch: r.ingressEpoch, Exchange: nonce}, now, target}
		// Reserve exactly once, even if the external arm declines.
		r.exchange = x
		return nil
	}); err != nil || !arm(x) || ctx.Err() != nil {
		return
	}
	_ = c.withRunVia(ctx, device, id, pin, func(r *record, now time.Time) error {
		if r.state != Pending || r.exchange != x || r.pairRetired || r.ingressEpoch != e.LiveIngressEpoch ||
			!now.Before(e.LiveIngressUntil) || !now.Before(e.LeaseUntil) || e.LiveIngress != x.Scope.Ingress {
			return ErrDenied
		}
		r.exchangeArmed = true
		return nil
	})
}

func (c *Coordinator) ReadFieldExchange(ctx context.Context, device, id, target string) (FieldExchange, bool) {
	if c == nil || ctx == nil || ctx.Err() != nil {
		return FieldExchange{}, false
	}
	g, ok := c.gate.(EvidenceGate)
	if !ok {
		return FieldExchange{}, false
	}
	var e RoundEvidence
	var out FieldExchange
	err := c.withRunVia(ctx, device, id, evidenceReadGate{g, id, &e}, func(r *record, now time.Time) error {
		if r.state != Completed || r.run.Environment != Field || r.pairRetired ||
			!r.exchangeArmed || r.exchange.Target != target || r.ingressEpoch != e.LiveIngressEpoch ||
			e.LiveIngress != r.exchange.Scope.Ingress || !now.Before(e.LiveIngressUntil) || !now.Before(e.LeaseUntil) {
			return ErrDenied
		}
		out = r.exchange
		return nil
	})
	return out, err == nil
}
