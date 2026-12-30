package remote

import (
	"context"
	"crypto/tls"
	"encoding/base64"

	"wayfinder/internal/remote/trustprep"
)

const ReplaceNewSubprotocol = "wayfinder-replace-new-v1.1"
const ReplaceOldSubprotocol = "wayfinder-replace-old-v1.1"

type replacementKey struct{}
type isolatedReplacement struct {
	store *trustprep.Store
	flow  *trustprep.ReplacementFlow
}

func (s *Server) sameLabAuthority(store *trustprep.Store) bool {
	return s != nil && !s.product && store != nil && (s.pair == nil || s.pair == store) &&
		(s.read == nil || s.read.store == store) && (s.maint == nil || s.maint.local == store) &&
		(s.replace == nil || s.replace.store == store) && (s.recovery == nil || s.recovery.store == store)
}

func channelDigest(wire *tls.Conn, label string) (string, error) {
	state := wire.ConnectionState()
	secret, err := state.ExportKeyingMaterial("EXPORTER-wayfinder-"+label, nil, 32)
	if err != nil {
		return "", err
	}
	defer clear(secret)
	return fingerprint(secret), nil
}

// EnableIsolatedReplacement cannot confer self-replacement rights, change
// the Access policy or expose a listener. Applications must opt in locally.
func (s *Server) EnableIsolatedReplacement(explicit bool, store *trustprep.Store) error {
	if !explicit || !s.sameLabAuthority(store) || s.replace != nil {
		return trustprep.ErrDenied
	}
	flow, err := trustprep.NewReplacementFlow(true, store, func(ctx context.Context) (trustprep.ReplacementEvidence, error) {
		value, ok := ctx.Value(replacementKey{}).(trustprep.ReplacementEvidence)
		if !ok {
			return trustprep.ReplacementEvidence{}, trustprep.ErrDenied
		}
		return value, nil
	})
	if err != nil {
		return err
	}
	s.replace = &isolatedReplacement{store, flow}
	return nil
}

type replaceNewStart struct {
	ProtocolMajor int    `json:"protocolMajor"`
	ProtocolMinor int    `json:"protocolMinor"`
	OldDeviceID   string `json:"oldDeviceId"`
	PublicKey     string `json:"publicKey"`
	Alias         string `json:"alias"`
}

type replaceChallenge struct {
	RouterID  string                         `json:"routerId"`
	Challenge trustprep.ReplacementChallenge `json:"challenge"`
}

type replaceResult struct {
	Status      string `json:"status"`
	OperationID string `json:"operationId"`
	NewDeviceID string `json:"newDeviceId"`
	Code        string `json:"code,omitempty"`
}

// Force the exact signed UTC serialization on the Android wire. A principal
// deadline may be a Go time in the host's local zone even if it originated
// in an epoch-based Access claim; that offset text is not the signed value.
func canonicalReplacementEnvelope(router string, challenge trustprep.ReplacementChallenge) replaceChallenge {
	challenge.ExpiresAt = challenge.ExpiresAt.UTC()
	return replaceChallenge{router, challenge}
}

func (s *Server) replaceNew(ctx context.Context, wire *tls.Conn, p trustprep.Principal) {
	channel, err := channelDigest(wire, "replacement-v1")
	if err != nil {
		return
	}
	ctx = context.WithValue(ctx, replacementKey{}, trustprep.ReplacementEvidence{Principal: p, Channel: channel})
	var req replaceNewStart
	if readFrame(wire, &req) != nil || req.ProtocolMajor != 1 || req.ProtocolMinor != 1 || ctx.Err() != nil || !s.accessBefore(p.Expiry) {
		return
	}
	ch, err := s.replace.flow.Begin(ctx, req.OldDeviceID, req.PublicKey, req.Alias)
	if err != nil || ctx.Err() != nil || writeFrame(wire, canonicalReplacementEnvelope(s.RouterID, ch)) != nil {
		return
	}
	var proof Proof
	if readFrame(wire, &proof) != nil || ctx.Err() != nil || !s.accessBefore(p.Expiry) || len(proof.Signature) > 112 {
		return
	}
	sig, err := base64.RawURLEncoding.Strict().DecodeString(proof.Signature)
	if err != nil || !s.accessBefore(p.Expiry) {
		return
	}
	code, err := s.replace.flow.ProveNew(ctx, ch.ID, sig)
	if err != nil || ctx.Err() != nil {
		return
	}
	_ = writeFrame(wire, replaceResult{"awaitingOldDevice", ch.ID, ch.NewDeviceID, code})
	_ = wire.CloseWrite()
}

type replaceConfirm struct {
	OperationID string `json:"operationId"`
	NewDeviceID string `json:"newDeviceId"`
	Code        string `json:"code"`
}

func (s *Server) replaceOld(ctx context.Context, wire *tls.Conn, ready Ready, p trustprep.Principal, permit trustprep.Permit, live func() bool) {
	if !live() || !s.replace.store.AllowsLabSelfReplacement(permit) {
		return
	}
	channel, err := channelDigest(wire, "replacement-v1")
	if err != nil {
		return
	}
	ready.ProtocolMinor = 1
	ready.Capabilities = []string{"device.replace"}
	if writeFrame(wire, ready) != nil {
		return
	}
	var req replaceConfirm
	if readFrame(wire, &req) != nil || !live() {
		return
	}
	ctx = context.WithValue(ctx, replacementKey{}, trustprep.ReplacementEvidence{
		Principal: p, Channel: channel, Permit: permit, MayReplace: s.replace.store.AllowsLabSelfReplacement(permit),
	})
	if err = s.replace.flow.ConfirmOld(ctx, req.OperationID, req.NewDeviceID, req.Code); err != nil || ctx.Err() != nil {
		return
	}
	// A durable replacement just invalidated the old permit. Return only
	// this exact receipt on the still-bound wire, then close. A lost receipt
	// cannot resurrect the old grant.
	_ = writeFrame(wire, replaceResult{"replaced", req.OperationID, req.NewDeviceID, ""})
	_ = wire.CloseWrite()
}
