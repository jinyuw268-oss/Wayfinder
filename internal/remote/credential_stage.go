package remote

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	json "encoding/json/v2"
	"io"
	"time"

	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/trustprep"
)

const CredentialStageSubprotocol = "wayfinder-credential-stage-v1.1"
const stageOnlyCapability = "exit.stageReplacement"
const stageExpiryCapability = "stage.expiry"
const stageFrameLimit = 8 << 10

// The only valid opt-in is an explicit true on a product replacement.
// An omitted field keeps the original reply.
type stageExpiry bool

func (e *stageExpiry) UnmarshalJSON(raw []byte) error {
	if string(raw) != "true" {
		return errFrame
	}
	*e = true
	return nil
}

func stageDeadlineCurrent(until, now time.Time) bool {
	return now.Before(until) && !until.After(now.Add(changeplan.PreviewLifetime))
}

type credentialStageRequest struct {
	RequestID   string      `json:"requestId"`
	TargetID    string      `json:"targetId"`
	ReplaceOnly []byte      `json:"replaceOnly"`
	Expiry      stageExpiry `json:"expiry,omitzero"`
}

type credentialStageReceipt struct {
	changeplan.CredentialCandidate
	ExpiresAt time.Time `json:"expiresAt,omitzero"`
}

type credentialStageReply struct {
	RequestID string                  `json:"requestId"`
	Status    string                  `json:"status"`
	Candidate *credentialStageReceipt `json:"candidate,omitempty"`
}

func readGuardedCredentialFrame(r io.Reader, out *credentialStageRequest) error {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return errFrame
	}
	length := binary.BigEndian.Uint32(n[:])
	if length == 0 || length > stageFrameLimit {
		return errFrame
	}
	encoded := make([]byte, length)
	defer clear(encoded)
	if _, err := io.ReadFull(r, encoded); err != nil ||
		json.Unmarshal(encoded, out, json.RejectUnknownMembers(true)) != nil {
		clear(out.ReplaceOnly)
		return errFrame
	}
	return nil
}

func (m *isolatedMaintenance) stageCredential(ctx context.Context, wire *tls.Conn, ready Ready, p trustprep.Permit, live func() bool) {
	if m == nil || !m.stageEnabled || m.stage == nil || !live() {
		return
	}
	ready.Capabilities = []string{stageOnlyCapability}
	if m.product != nil {
		ready.Capabilities = append(ready.Capabilities, stageExpiryCapability)
	}
	if writeFrame(wire, ready) != nil {
		return
	}
	var req credentialStageRequest
	if readGuardedCredentialFrame(wire, &req) != nil {
		return
	}
	defer clear(req.ReplaceOnly)
	if bool(req.Expiry) && m.product == nil || !ident.MatchString(req.RequestID) || !ident.MatchString(req.TargetID) ||
		len(req.ReplaceOnly) == 0 || len(req.ReplaceOnly) > 4096 || !live() {
		return
	}
	reply := credentialStageReply{RequestID: req.RequestID, Status: "denied"}
	if m.product != nil {
		actor, ok := m.register(p)
		if !ok {
			return
		}
		ctx = withProductActor(ctx, actor)
	}
	permit := func(c context.Context, target string) bool {
		return c.Err() == nil && live() && (m.product == nil || m.product.permits(p.DeviceID(), changeplan.ReplaceApprovedExit, target)) && m.local.AllowsLabMaintenance(p, string(changeplan.ReplaceApprovedExit), target)
	}
	generation, _, current := m.local.LabMaintenanceLease(p)
	var allowed bool
	if current && changeplan.CredentialV11CounterFits(generation) {
		allowed = permit(ctx, req.TargetID)
		if !allowed && m.product != nil && ctx.Err() == nil && live() {
			m.local.RecordWriteDenial(p)
		}
	}
	if allowed && (m.product == nil || m.engine != nil && m.engine.ReconcileProductCredentials(ctx) == nil) {
		candidate, err := m.stage.StageCredential(ctx, req.TargetID, req.ReplaceOnly, permit)
		if err == nil && live() && changeplan.CredentialV11CounterFits(candidate.Revision) {
			if m.product != nil {
				for _, id := range candidate.Targets {
					if !permit(ctx, id) {
						return
					}
				}
				if !permit(ctx, req.TargetID) || !stageDeadlineCurrent(candidate.ValidUntil, time.Now()) {
					return
				}
			}
			receipt := credentialStageReceipt{CredentialCandidate: candidate}
			if req.Expiry {
				receipt.ExpiresAt = candidate.ValidUntil.UTC()
			}
			reply.Status, reply.Candidate = "staged", &receipt
		}
	}
	if ctx.Err() == nil && live() {
		_ = writeFrame(wire, reply)
		_ = wire.CloseWrite()
	}
}
