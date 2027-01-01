package trustprep

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

const inviteTTL = 120 * time.Second

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

type invite struct {
	Expected string          `json:"expected,omitempty"`
	Sponsor  *productSponsor `json:"sponsor,omitempty"`
	Epoch    uint64          `json:"epoch"`
	Until    time.Time       `json:"until"`
	Scope    []string        `json:"scope"`
	Device   Device          `json:"device"`
	Claim    Claim           `json:"claim"`
	Proved   bool            `json:"proved"`
}

type Invitation struct {
	Secret  string
	Ref     string
	Expires time.Time
}

// Claim requires a trusted transport that validates the outer Access identity
// and inner TLS before passing a principal here.
type Claim struct {
	Ref             string    `json:"ref"`
	Nonce           string    `json:"nonce"`
	TrustIdentity   string    `json:"trustIdentity"`
	Epoch           uint64    `json:"epoch"`
	DeviceID        string    `json:"deviceId"`
	PrincipalDigest string    `json:"principalDigest"`
	Alias           string    `json:"alias"`
	Scope           []string  `json:"scope"`
	Until           time.Time `json:"until"`
}

func (c Claim) SigningBytes() []byte {
	var b bytes.Buffer
	b.WriteString("wayfinder-trustprep-pair-v1\x00")
	for _, v := range []string{c.Ref, c.Nonce, c.TrustIdentity, strconv.FormatUint(c.Epoch, 10),
		c.DeviceID, c.PrincipalDigest, c.Alias, strings.Join(c.Scope, "|"), c.Until.UTC().Format(time.RFC3339Nano)} {
		var size [4]byte
		binary.BigEndian.PutUint32(size[:], uint32(len(v)))
		b.Write(size[:])
		b.WriteString(v)
	}
	return b.Bytes()
}

func (c Claim) ConfirmationCode() string { return hash(string(c.SigningBytes()))[:8] }

func (a *Admin) Invite(ctx context.Context, requested []string) (Invitation, error) {
	return a.issue(ctx, requested, "", 0)
}

func (a *Admin) InvitePhone(ctx context.Context, requested []string, expected string, epoch uint64) (Invitation, error) {
	if epoch == 0 || !digestPattern.MatchString(expected) {
		return Invitation{}, ErrDenied
	}
	return a.issue(ctx, requested, expected, epoch)
}

func (a *Admin) issue(ctx context.Context, requested []string, expected string, epoch uint64) (Invitation, error) {
	s := a.lockConfirmed(ctx, "invite", true)
	if s == nil {
		return Invitation{}, ErrDenied
	}
	defer s.mu.Unlock()
	scope := slices.Clone(requested)
	slices.Sort(scope)
	if !scopeOK(scope) {
		return Invitation{}, ErrInvalid
	}
	raw, err := newID(32)
	if err != nil {
		return Invitation{}, err
	}
	ref := hash(raw)
	var out Invitation
	err = s.change("invite", "", func(n *stored, now time.Time) error {
		if !s.armed || n.Frozen || expected != "" && (n.Epoch != epoch || n.AuthGeneration == "" || n.Devices[expected].Revoked) {
			return ErrDenied
		}
		for k, v := range n.Invites {
			if !now.Before(v.Until) || expected != "" && v.Expected == expected {
				delete(n.Invites, k)
			}
		}
		if _, ok := n.Invites[ref]; ok || len(n.Invites) >= maxInvites {
			return ErrDenied
		}
		until := now.Add(inviteTTL)
		n.Invites[ref] = invite{Expected: expected, Epoch: n.Epoch, Until: until, Scope: scope}
		out = Invitation{raw, ref, until}
		return nil
	})
	if err != nil {
		return Invitation{}, err
	}
	return out, nil
}

func (a *Admin) Cancel(ctx context.Context, ref string) error {
	if !a.confirmed(ctx, "cancel") || !digestPattern.MatchString(ref) {
		return ErrDenied
	}
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.change("cancel", "", func(n *stored, _ time.Time) error {
		if _, ok := n.Invites[ref]; !ok {
			return ErrDenied
		}
		delete(n.Invites, ref)
		return nil
	})
}

func (s *Store) BeginPair(secret string, p Principal, public, alias string) (Claim, error) {
	if len(secret) != 43 || !validLabel(alias) {
		return Claim{}, ErrDenied
	}
	raw, err := base64.RawURLEncoding.DecodeString(secret)
	if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != secret {
		return Claim{}, ErrDenied
	}
	_, id, err := parseKey(public)
	if err != nil {
		return Claim{}, ErrDenied
	}
	nonce, err := newID(24)
	if err != nil {
		return Claim{}, err
	}
	ref := hash(secret)
	s.mu.Lock()
	defer s.mu.Unlock()
	var out Claim
	err = s.change("pairBegin", id, func(n *stored, now time.Time) error {
		if !s.armed || n.Frozen || !validPrincipal(p, now) {
			return ErrDenied
		}
		i, ok := n.Invites[ref]
		if !ok || i.Epoch != n.Epoch || i.Expected != "" && i.Expected != id || i.Device.ID != "" || !now.Before(i.Until) || !i.acceptsSponsor(n, p, now) || i.Sponsor != nil && len(alias) > 80 {
			return ErrDenied
		}
		if _, exists := n.Devices[id]; exists || len(n.Devices) >= maxDevices {
			return ErrDenied
		}
		for _, pending := range n.Invites {
			if pending.Device.ID == id && now.Before(pending.Until) {
				return ErrDenied
			}
		}
		d := Device{ID: id, PublicKey: public, Issuer: p.Issuer, Subject: p.Subject, Alias: alias, Role: Viewer, Scope: slices.Clone(i.Scope)}
		claim := Claim{ref, nonce, n.Identity, n.Epoch, id, hash(p.Issuer + "\x00" + p.Subject), alias, slices.Clone(i.Scope), earlier(i.Until, p.Expiry.UTC())}
		i.Device = d
		i.Claim = claim
		n.Invites[ref] = i
		out = claim
		out.Scope = slices.Clone(claim.Scope)
		return nil
	})
	if err != nil {
		if err == ErrDenied {
			s.recordDenied("pair-begin", id, "invalid-or-used-invitation")
		}
		return Claim{}, err
	}
	return out, nil
}

func (s *Store) ProvePair(ref string, p Principal, signature []byte) (string, error) {
	if !digestPattern.MatchString(ref) || len(signature) < 8 || len(signature) > 80 {
		return "", ErrDenied
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.data.Invites[ref].Device.ID
	var code string
	err := s.change("pairProof", id, func(n *stored, now time.Time) error {
		if !s.armed || n.Frozen || !validPrincipal(p, now) {
			return ErrDenied
		}
		i, ok := n.Invites[ref]
		if !ok || !i.acceptsSponsor(n, p, now) || i.Proved || i.Device.ID == "" || !now.Before(i.Claim.Until) ||
			i.Device.Issuer != p.Issuer || i.Device.Subject != p.Subject {
			return ErrDenied
		}
		k, _, e := parseKey(i.Device.PublicKey)
		if e != nil {
			return ErrDenied
		}
		digest := sha256.Sum256(i.Claim.SigningBytes())
		if !ecdsa.VerifyASN1(k, digest[:], signature) {
			return ErrDenied
		}
		i.Proved = true
		n.Invites[ref] = i
		code = i.Claim.ConfirmationCode()
		return nil
	})
	if err != nil {
		if err == ErrDenied {
			s.recordDenied("pair-proof", id, "invalid-or-used-proof")
		}
		return "", err
	}
	return code, nil
}

func (a *Admin) Confirm(ctx context.Context, ref, expectedID, matchingCode string) error {
	return a.approvePhone(ctx, ref, expectedID, matchingCode, "", nil)
}

// ConfirmPhone consumes only an invitation dedicated to this authenticated
// setup channel. Approved operations and the key are committed together.
func (a *Admin) ConfirmPhone(ctx context.Context, ref, expectedID, code string, scope []MaintenanceScope) error {
	return a.approvePhone(ctx, ref, expectedID, code, expectedID, cloneMaintenance(scope))
}

func (a *Admin) approvePhone(ctx context.Context, ref, expectedID, matchingCode, bound string, operations []MaintenanceScope) error {
	if !digestPattern.MatchString(ref) ||
		!digestPattern.MatchString(expectedID) || len(matchingCode) != 8 {
		return ErrDenied
	}
	s := a.lockConfirmed(ctx, "pairConfirm", true)
	if s == nil {
		return ErrDenied
	}
	defer s.mu.Unlock()
	return s.change("pairConfirm", expectedID, func(n *stored, now time.Time) error {
		if !s.armed || n.Frozen {
			return ErrDenied
		}
		i, ok := n.Invites[ref]
		if !ok || i.Expected != bound || i.Sponsor != nil || !i.Proved || i.Device.ID != expectedID || !now.Before(i.Claim.Until) ||
			!exact(i.Claim.ConfirmationCode(), matchingCode) {
			return ErrDenied
		}
		if _, exists := n.Devices[expectedID]; exists || len(n.Devices) >= maxDevices {
			return ErrDenied
		}
		d := i.Device
		if bound != "" {
			if n.AuthGeneration == "" || n.AuthGeneration == missingAuth || ctx.Err() != nil {
				return ErrDenied
			}
			if len(operations) > 0 {
				d.Role = LabMaintainer
				for _, op := range operations {
					if elevatedLabAction(op.Action) {
						d.Role = LabAuthorizationAdmin
					}
				}
				d.Maintenance = operations
				if !validDeviceRole(d.Role, d.Scope, operations) {
					return ErrDenied
				}
			}
			d.Enrolled = true
			n.Resume = true
		}
		d.Generation = 1
		d.RegisteredAt = now
		n.Devices[expectedID] = d
		delete(n.Invites, ref)
		return nil
	})
}

func validInvite(i invite, epoch uint64) bool {
	if i.Expected != "" && (!digestPattern.MatchString(i.Expected) || i.Sponsor != nil || i.Device.ID != "" && i.Device.ID != i.Expected) {
		return false
	}
	if p := i.Sponsor; p != nil && (!digestPattern.MatchString(p.Admin) || !digestPattern.MatchString(p.Lost) || p.Admin == p.Lost ||
		p.Generation == 0 || len(i.Device.Alias) > 80) {
		return false
	}
	if i.Epoch != epoch || i.Until.IsZero() || !scopeOK(i.Scope) {
		return false
	}
	if i.Device.ID == "" {
		d, c := i.Device, i.Claim
		if len(d.Scope) != 0 || len(c.Scope) != 0 {
			return false
		}
		d.Scope, c.Scope = nil, nil
		return !i.Proved && reflect.DeepEqual(d, Device{}) && reflect.DeepEqual(c, Claim{})
	}
	d, c := i.Device, i.Claim
	_, id, e := parseKey(d.PublicKey)
	return e == nil && d.ID == id && id == c.DeviceID && d.Role == Viewer && !d.Revoked && !d.SelfReplace && !d.Enrolled && len(d.Maintenance) == 0 && d.Generation == 0 &&
		d.RegisteredAt.IsZero() && validLabel(d.Alias) && d.Alias == c.Alias &&
		issuerPattern.MatchString(d.Issuer) && validSubject(d.Subject) && c.PrincipalDigest == hash(d.Issuer+"\x00"+d.Subject) &&
		c.Epoch == epoch && digestPattern.MatchString(c.Ref) && idPattern.MatchString(c.Nonce) && idPattern.MatchString(c.TrustIdentity) &&
		!c.Until.IsZero() && !c.Until.After(i.Until) && slices.Equal(i.Scope, d.Scope) && slices.Equal(i.Scope, c.Scope)
}
