package remote

import (
	"context"
	"crypto/tls"
	"errors"
	"time"

	"wayfinder/internal/remote/changeplan"

	"wayfinder/internal/remote/productwrite"
	"wayfinder/internal/remote/trustprep"
)

const ProductStrictWriteSubprotocol = "wayfinder-strict-write-v1.1"
const ProductStrictWriteCapability = "strict.write.approvedExit"

type productWriteBegin struct {
	ID      string               `json:"requestId"`
	Command productwrite.Command `json:"command"`
}

type productWriteChallenge struct {
	ID        string                 `json:"requestId"`
	Challenge productwrite.Challenge `json:"challenge"`
}

type productWriteProof struct {
	ID          string `json:"requestId"`
	ChallengeID string `json:"challengeId"`
	Signature   string `json:"signature"`
}

type productWriteResult struct {
	ID     string               `json:"requestId"`
	Status string               `json:"status"`
	Result *productwrite.Result `json:"result,omitempty"`
}

// AllowsCommand also rejects malformed commands and a stopped writer. After
// a refusal, record only forbidden actions and well-formed scope failures.
func strictWriteScopeRefusal(ctx, lifetime context.Context, command productwrite.Command, live func() bool) bool {
	forbidden := command.Step == "strict.release" || command.Step == "proxy.forward"
	return (forbidden || command.Valid()) && live() && ctx.Err() == nil && lifetime.Err() == nil
}

// The Access assertion is obtained only from the already-verified ingress
// header. It never occurs in an app frame or response. One connection carries
// exactly one command and its returned challenge; nothing is auto-retried.
func (s *Server) productStrictWrite(ctx context.Context, wire *tls.Conn, ready Ready,
	device, principalDigest, assertion string, possessionUntil time.Time, permit trustprep.Permit, live func() bool,
) {
	core := s.strictWrite
	ready.Capabilities = []string{ProductStrictWriteCapability}
	if !live() || !s.accessBefore(possessionUntil) || writeFrame(wire, ready) != nil {
		return
	}
	var call productWriteBegin
	if readFrame(wire, &call) != nil || !live() || !s.accessBefore(possessionUntil) || !ident.MatchString(call.ID) {
		return
	}
	// The optional owner catalogue is a second, device-specific ceiling.
	// A direct protocol offer must not bypass a removed preview grant.
	if !core.AllowsCommand(permit, call.Command) ||
		s.read.preview != nil && !(readSession{s.read, permit}).previewAllowed(call.Command.Target) {
		if strictWriteScopeRefusal(ctx, core.Lifetime(), call.Command, live) && s.accessBefore(possessionUntil) {
			s.read.store.RecordWriteDenial(permit)
		}
		return
	}
	out := productWriteResult{ID: call.ID, Status: "unavailable"}
	ch, err := core.Begin(ctx, productwrite.BeginRequest{Assertion: assertion, DeviceID: device, Command: call.Command})
	if err != nil || !ch.ValidFor(s.RouterID, device, call.Command) || ch.PrincipalDigest != principalDigest {
		if live() {
			_ = writeFrame(wire, out)
			_ = wire.CloseWrite()
		}
		return
	}
	// Hard lifetime comes from the signed command challenge and the existing
	// Access/session context, not from a relative client timeout or clock.
	cutoff := time.UnixMilli(ch.ExpiresUnixMS)
	if !live() || !s.accessBefore(cutoff) || wire.SetDeadline(cutoff) != nil ||
		writeFrame(wire, productWriteChallenge{ID: call.ID, Challenge: ch}) != nil {
		return
	}
	var signed productWriteProof
	if readFrame(wire, &signed) != nil || !live() || !s.accessBefore(cutoff) ||
		signed.ID != call.ID || signed.ChallengeID != ch.ID || len(signed.Signature) < 8 || len(signed.Signature) > 112 ||
		!core.AllowsCommand(permit, call.Command) {
		return
	}
	res, err := core.Execute(ctx, productwrite.SignedRequest{Assertion: assertion, DeviceID: device,
		Command: call.Command, ChallengeID: ch.ID, Signature: signed.Signature})
	if !live() {
		return
	}
	// If the deadline prevents a receipt from reaching the device, the
	// outcome is unknown to that device. A later approved query uses a fresh
	// challenge, never an automatic retry of the prior mutating operation.
	isLocalReceipt := errors.Is(err, changeplan.ErrLocal) && res.Preview == nil &&
		res.Receipt != nil && res.Receipt.Phase == changeplan.LocalOnly
	if (err == nil || isLocalReceipt) && (res.Preview != nil) != (res.Receipt != nil) {
		// "ok" means the redacted receipt is valid, not that a write succeeded.
		out.Status, out.Result = "ok", &res
	}
	_ = writeFrame(wire, out)
	_ = wire.CloseWrite()
}
