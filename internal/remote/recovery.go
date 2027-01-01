package remote

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"strings"
	"time"

	"wayfinder/internal/remote/trustprep"
)

const RecoverySubprotocol = "wayfinder-recovery-v1.1"

type factorChallenge struct {
	Router          string `json:"routerId"`
	Channel         string `json:"channel"`
	ExpiresAt       string `json:"expiresAt"`
	WebKeyOrigin    string `json:"webKeyOrigin,omitempty"`
	WebKeyChallenge string `json:"webKeyChallenge,omitempty"`
}

type IndependentFactorEvidence struct {
	Channel       string
	AccessIssuer  string
	AccessSubject string
	VerifiedAt    time.Time
}

// VerifyIndependentFactor must validate a genuinely independent factor
// assertion, including its signature, issuer, fresh challenge and one-use
// semantics. A password/email from the Access identity or a client-declared
// timestamp is insufficient. The normal executable supplies no verifier.
type VerifyIndependentFactor func(context.Context, trustprep.Principal, string, string) (IndependentFactorEvidence, error)

type recoveryEvidenceKey struct{}
type isolatedRecovery struct {
	store  *trustprep.Store
	engine *trustprep.EmergencyRecovery
	verify VerifyIndependentFactor
	webKey *ProductWebKeyRecovery
}

func (s *Server) EnableIsolatedEmergencyRecovery(explicit bool, store *trustprep.Store, factor VerifyIndependentFactor) error {
	return s.enableEmergencyRecovery(explicit, store, factor, nil)
}

func (s *Server) enableEmergencyRecovery(explicit bool, store *trustprep.Store, factor VerifyIndependentFactor, webKey *ProductWebKeyRecovery) error {
	if !explicit || !s.sameLabAuthority(store) || (factor == nil) == (webKey == nil) ||
		(webKey != nil && !webKey.valid()) || s.recovery != nil {
		return trustprep.ErrDenied
	}
	engine, err := trustprep.NewEmergencyRecovery(true, store, func(ctx context.Context) (trustprep.RecoveryEvidence, error) {
		v, ok := ctx.Value(recoveryEvidenceKey{}).(trustprep.RecoveryEvidence)
		if !ok {
			return trustprep.RecoveryEvidence{}, trustprep.ErrDenied
		}
		return v, nil
	})
	if err != nil {
		return err
	}
	s.recovery = &isolatedRecovery{store: store, engine: engine, verify: factor, webKey: webKey}
	return nil
}

// verifyFactor keeps the factor's key fingerprint local and requires it
// only on the WebAuthn mode. The distinct pinned Ed25519 signer retains
// its existing verifier and cannot be selected as fallback for this mode.
func (r *isolatedRecovery) verifyFactor(ctx context.Context, p trustprep.Principal, channel, assertion string) (IndependentFactorEvidence, string, error) {
	if r == nil || ctx == nil || ctx.Err() != nil {
		return IndependentFactorEvidence{}, "", trustprep.ErrDenied
	}
	if r.webKey != nil {
		if !r.webKey.valid() || r.verify != nil {
			return IndependentFactorEvidence{}, "", trustprep.ErrDenied
		}
		v, e := r.webKey.verify(ctx, p, channel, assertion)
		if e != nil || ctx.Err() != nil || !hexHash.MatchString(v.KeyID) {
			return IndependentFactorEvidence{}, "", trustprep.ErrDenied
		}
		return v.Factor, v.KeyID, nil
	}
	if r.verify == nil {
		return IndependentFactorEvidence{}, "", trustprep.ErrDenied
	}
	v, e := r.verify(ctx, p, channel, assertion)
	return v, "", e
}

type recoveryStart struct {
	Mode            string `json:"mode"`
	FactorAssertion string `json:"factorAssertion"`
	Code            string `json:"code,omitempty"`
	DeviceID        string `json:"deviceId,omitempty"`
	PublicKey       string `json:"publicKey,omitempty"`
	Alias           string `json:"alias,omitempty"`
}

type recoveryDeviceChallenge struct {
	ID        string   `json:"id"`
	Nonce     string   `json:"nonce"`
	Trust     string   `json:"trustIdentity"`
	Channel   string   `json:"channel"`
	Principal string   `json:"principalDigest"`
	DeviceID  string   `json:"deviceId"`
	Alias     string   `json:"alias"`
	Scope     []string `json:"scope"`
	Epoch     uint64   `json:"epoch"`
	ExpiresAt string   `json:"expiresAt"`
}

type recoveryResult struct {
	Status   string `json:"status"`
	DeviceID string `json:"deviceId"`
	Revoked  int    `json:"revokedCount,omitempty"`
	Code     string `json:"successorCode,omitempty"`
}

func (s *Server) recoverDevice(ctx context.Context, wire *tls.Conn, p trustprep.Principal) {
	channel, err := channelDigest(wire, "independent-recovery-v1")
	if err != nil {
		return
	}
	now := s.now()
	deadline := minTime(p.Expiry, now.Add(45*time.Second))
	if !deadline.After(now) {
		return
	}
	factorUntil := deadline
	offer := factorChallenge{Router: s.RouterID, Channel: channel, ExpiresAt: timeField(factorUntil)}
	if s.recovery.webKey != nil {
		// Headroom remains below the provider's independent 30-second limit;
		// only the live second device can return this bound assertion.
		factorUntil = minTime(deadline, now.Add(28*time.Second))
		var e error
		offer, e = s.recovery.webKey.offer(ctx, p, offer, factorUntil)
		if e != nil {
			return
		}
	}
	_ = wire.SetDeadline(time.Now().Add(factorUntil.Sub(now)))
	if !s.accessBefore(factorUntil) || writeFrame(wire, offer) != nil {
		return
	}
	var start recoveryStart
	if readFrame(wire, &start) != nil || ctx.Err() != nil || !s.accessBefore(factorUntil) ||
		len(start.FactorAssertion) < 16 || len(start.FactorAssertion) > 4096 || strings.ContainsAny(start.FactorAssertion, "\r\n\x00") {
		return
	}
	resp, factorKey, err := s.recovery.verifyFactor(ctx, p, channel, start.FactorAssertion)
	start.FactorAssertion = ""
	now = s.now()
	if err != nil || ctx.Err() != nil || resp.VerifiedAt.IsZero() || resp.VerifiedAt.After(now) ||
		now.Sub(resp.VerifiedAt) > 60*time.Second || resp.Channel != channel ||
		resp.AccessIssuer != p.Issuer || resp.AccessSubject != p.Subject || !s.accessBefore(factorUntil) {
		return
	}
	_ = wire.SetDeadline(time.Now().Add(deadline.Sub(now)))
	ev := trustprep.RecoveryEvidence{Principal: p, ChannelBinding: channel, IndependentMFAAt: resp.VerifiedAt, IndependentKeyID: factorKey}
	var result recoveryResult
	switch start.Mode {
	case "redeem":
		if start.DeviceID != "" || len(start.Code) != 43 || start.PublicKey == "" || start.Alias == "" {
			return
		}
		// No old grant is required. The narrow recovery proof and independent
		// verified factor are both required in the underlying trust core.
		scoped := context.WithValue(ctx, recoveryEvidenceKey{}, ev)
		ch, err := s.recovery.engine.Begin(scoped, start.Code, start.PublicKey, start.Alias)
		start.Code = ""
		if err != nil || ctx.Err() != nil {
			return
		}
		if writeFrame(wire, recoveryDeviceChallenge{ch.ID, ch.Nonce, ch.TrustIdentity, ch.Channel, ch.PrincipalHash,
			ch.DeviceID, ch.Alias, ch.Scope, ch.Epoch, ch.ExpiresAt.UTC().Format(time.RFC3339Nano)}) != nil {
			return
		}
		var proof Proof
		if readFrame(wire, &proof) != nil || ctx.Err() != nil || !s.accessBefore(deadline) || len(proof.Signature) > 112 {
			return
		}
		sig, err := base64.RawURLEncoding.Strict().DecodeString(proof.Signature)
		if err != nil || !s.accessBefore(deadline) {
			return
		}
		done, err := s.recovery.engine.Finish(scoped, ch.ID, sig)
		if err != nil || ctx.Err() != nil || done.Successor == nil {
			return
		}
		secret, ok := done.Successor.TakeCodeForLocalDisplay()
		if !ok {
			return
		}
		result = recoveryResult{"recovered", done.DeviceID, done.RevokedCount, secret}
	case "reissue", "confirm":
		if start.PublicKey != "" || start.Alias != "" || !hexHash.MatchString(start.DeviceID) ||
			(start.Mode == "reissue" && start.Code != "") || (start.Mode == "confirm" && len(start.Code) != 43) {
			return
		}
		grant, err := s.recovery.store.PrepareDeviceProof(start.DeviceID, p)
		if err != nil || grant.Standing != "" {
			return
		}
		pub, id, err := publicKey(grant.PublicKey)
		if err != nil || id != start.DeviceID {
			return
		}
		expires := minTime(deadline, s.now().Add(s.proofTTL))
		ch := Challenge{Version, s.RouterID, id, randomID(18), fingerprint([]byte(p.Issuer + "\x00" + p.Subject)), randomID(32), timeField(expires)}
		if writeFrame(wire, ch) != nil {
			return
		}
		var proof Proof
		if readFrame(wire, &proof) != nil || ctx.Err() != nil || !s.accessBefore(expires) || !verifyProof(ch, proof, pub) {
			return
		}
		permit, err := s.recovery.store.PermitAfterChallenge(grant)
		if err != nil || !s.recovery.store.SessionCurrent(permit) {
			return
		}
		if !s.accessBefore(deadline) {
			return
		}
		ev.BoundDeviceID = id
		ev.BoundPermit = permit
		scoped := context.WithValue(ctx, recoveryEvidenceKey{}, ev)
		if start.Mode == "confirm" {
			err = s.recovery.engine.ConfirmSuccessorSaved(scoped, start.Code)
			start.Code = ""
			if err != nil {
				return
			}
			result = recoveryResult{"saved", id, 0, ""}
		} else {
			material, err := s.recovery.engine.ReissueSuccessor(scoped)
			if err != nil || material == nil {
				return
			}
			secret, ok := material.TakeCodeForLocalDisplay()
			if !ok {
				return
			}
			result = recoveryResult{"reissued", id, 0, secret}
		}
	default:
		return
	}
	if ctx.Err() == nil && s.accessBefore(p.Expiry) {
		_ = writeFrame(wire, result)
	}
	result.Code = ""
	_ = wire.CloseWrite()
}
