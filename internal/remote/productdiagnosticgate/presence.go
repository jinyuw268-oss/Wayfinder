package productdiagnosticgate

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	json "encoding/json/v2"
	"strconv"
	"strings"
	"sync"
	"time"
)

// PresenceKey returns only an independently enrolled, owner-verified
// per-operation user-authentication key. Ordinary device login keys, local
// booleans and HMACs are not interchangeable with this enrollment.
type PresenceKey func(context.Context) (string, error)

type PresenceSession struct {
	session        *Session
	channel, login string
	key            PresenceKey
	mu             sync.Mutex
	pending        *presenceRequest
}

type presenceRequest struct {
	request  string
	key      string
	started  time.Time
	payload  []byte
	approved ApprovedNode
}

type presenceFrame struct {
	Action    string `json:"action"`
	RequestID string `json:"requestId"`
	TargetID  string `json:"targetId"`
	Signature string `json:"signature,omitempty"`
}

type proofOffer struct {
	State        string `json:"state"`
	RequestID    string `json:"requestId"`
	TargetID     string `json:"targetId"`
	SigningBytes string `json:"signingBytes"`
	ExpiresAt    string `json:"expiresAt"`
}

const presenceWindow = 20 * time.Second

func NewPresenceSession(ctx context.Context, s *Session, channel, login string, key PresenceKey) (*PresenceSession, error) {
	if s == nil || ctx == nil || ctx.Err() != nil || !id.MatchString(channel) || key == nil {
		return nil, ErrUnavailable
	}
	if _, ok := presencePublic(login); !ok {
		return nil, ErrUnavailable
	}
	p := &PresenceSession{session: s, channel: channel, login: login, key: key}
	if _, _, ok := p.currentKey(ctx); !ok {
		return nil, ErrUnavailable
	}
	return p, nil
}
func presencePublic(raw string) (*ecdsa.PublicKey, bool) {
	if len(raw) > 160 {
		return nil, false
	}
	der, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil || base64.RawURLEncoding.EncodeToString(der) != raw {
		return nil, false
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, false
	}
	key, ok := parsed.(*ecdsa.PublicKey)
	return key, ok && key.Curve == elliptic.P256()
}
func (p *PresenceSession) currentKey(ctx context.Context) (string, *ecdsa.PublicKey, bool) {
	if ctx.Err() != nil || !p.session.current(ctx, p.session.scope) {
		return "", nil, false
	}
	raw, err := p.key(ctx)
	if err != nil || ctx.Err() != nil {
		return "", nil, false
	}
	k, ok := presencePublic(raw)
	login, _ := presencePublic(p.login)
	if !ok || login == nil || k.Equal(login) {
		return "", nil, false
	}
	return raw, k, true
}

func (p *PresenceSession) Handle(ctx context.Context, frame []byte) ([]byte, error) {
	if p == nil || ctx == nil || ctx.Err() != nil || len(frame) == 0 || len(frame) > 1024 || !p.mu.TryLock() {
		return nil, ErrUnavailable
	}
	defer p.mu.Unlock()
	var f presenceFrame
	if json.Unmarshal(frame, &f, json.RejectUnknownMembers(true)) != nil || !requestID.MatchString(f.RequestID) || f.TargetID != p.session.scope.TargetID {
		return nil, ErrUnavailable
	}
	if f.Action == "probe.status" && f.Signature == "" {
		return p.session.Handle(ctx, frame)
	}
	raw, key, ok := p.currentKey(ctx)
	if !ok {
		p.pending = nil
		return nil, ErrUnavailable
	}
	now := p.session.now()
	switch f.Action {
	case "probe.prepare":
		if now.IsZero() || f.Signature != "" {
			return nil, ErrUnavailable
		}
		if old := p.pending; old != nil && !now.Before(old.started) && now.Before(old.started.Add(presenceWindow)) {
			return nil, ErrUnavailable
		}
		var nonce [32]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return nil, ErrUnavailable
		}
		scope := p.session.scope
		approved, err := p.session.provider.opts.Current(ctx, scope)
		if err != nil || approved.Scope != scope || !digest.MatchString(approved.NodeInstanceDigest) || !digest.MatchString(approved.DestinationSeal) || ctx.Err() != nil {
			return nil, ErrUnavailable
		}
		fields := []string{"wayfinder-product-fixed-presence-v1", p.channel, scope.Router, scope.PrincipalDigest, scope.DeviceDigest,
			strconv.FormatUint(scope.Generation, 10), strconv.FormatUint(scope.ProfileRevision, 10), scope.TargetID, f.RequestID,
			approved.NodeInstanceDigest, approved.DestinationSeal, strconv.FormatInt(now.Add(presenceWindow).UnixMilli(), 10), base64.RawURLEncoding.EncodeToString(nonce[:])}
		payload := []byte(strings.Join(fields, "\x00"))
		p.pending = &presenceRequest{f.RequestID, raw, now, payload, approved}
		return json.Marshal(proofOffer{"confirmation_required", f.RequestID, f.TargetID, base64.RawURLEncoding.EncodeToString(payload), now.Add(presenceWindow).UTC().Format(time.RFC3339Nano)}, json.Deterministic(true))
	case "probe.start":
		pending := p.pending
		p.pending = nil // denied, expired, forged and failed starts are not replayable.
		if pending == nil || f.Signature == "" || len(f.Signature) > 104 || pending.request != f.RequestID || pending.key != raw ||
			now.Before(pending.started) || !now.Before(pending.started.Add(presenceWindow)) {
			return nil, ErrUnavailable
		}
		sig, err := base64.RawURLEncoding.Strict().DecodeString(f.Signature)
		hash := sha256.Sum256(pending.payload)
		if err != nil || base64.RawURLEncoding.EncodeToString(sig) != f.Signature || !ecdsa.VerifyASN1(key, hash[:], sig) || ctx.Err() != nil {
			return nil, ErrUnavailable
		}
		canonical, err := json.Marshal(commandFrame{f.Action, f.RequestID, f.TargetID})
		if err != nil {
			return nil, ErrUnavailable
		}
		return p.session.handle(ctx, canonical, &pending.approved)
	default:
		return nil, ErrUnavailable
	}
}
