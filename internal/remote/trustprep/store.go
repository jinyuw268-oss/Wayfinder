// Package trustprep is an offline preparation slice for local device authority.
// It has no HTTP listener, startup registration, or production caller.
package trustprep

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

var ErrDenied = errors.New("local authority denied")
var ErrUnsafe = errors.New("local trust storage unavailable or inconsistent")
var ErrInvalid = errors.New("invalid local trust request")

var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var issuerPattern = regexp.MustCompile(`^https://[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.cloudflareaccess\.com$`)

const Viewer = "viewer"
const ReadSnapshot = "snapshot.get"
const maxDevices = 64
const maxInvites = 32
const maxAudit = 1000

type Principal struct {
	Issuer  string
	Subject string
	Expiry  time.Time
}

type Device struct {
	ID           string             `json:"deviceId"`
	PublicKey    string             `json:"publicKey"`
	Issuer       string             `json:"issuer"`
	Subject      string             `json:"subject"`
	Alias        string             `json:"alias"`
	Role         string             `json:"role"`
	Scope        []string           `json:"scope"`
	Maintenance  []MaintenanceScope `json:"maintenance,omitempty"`
	Enrolled     bool               `json:"enrolled,omitzero"`
	SelfReplace  bool               `json:"selfReplace,omitempty"`
	Generation   uint64             `json:"generation"`
	Revoked      bool               `json:"revoked"`
	RegisteredAt time.Time          `json:"registeredAt"`
}

type Event struct {
	OperationID string    `json:"operationId,omitempty"`
	Result      string    `json:"result,omitempty"`
	At          time.Time `json:"at"`
	Action      string    `json:"action"`
	DeviceRef   string    `json:"deviceRef"`
	Revision    uint64    `json:"revision"`
}

type stored struct {
	Version        uint64            `json:"version"`
	Revision       uint64            `json:"revision"`
	Epoch          uint64            `json:"epoch"`
	Identity       string            `json:"identity"`
	Resume         bool              `json:"resume,omitzero"`
	AuthGeneration string            `json:"authGeneration,omitempty"`
	Frozen         bool              `json:"frozen"`
	Devices        map[string]Device `json:"devices"`
	Invites        map[string]invite `json:"invites"`
	Audit          []Event           `json:"audit"`
	Recovery       *recoverySlot     `json:"recovery,omitempty"`
}

type Store struct {
	mu          sync.Mutex
	dir         string
	dirInfo     os.FileInfo
	lock        *os.File
	data        stored
	armed       bool
	poisoned    bool
	closed      bool
	signal      chan struct{}
	instance    string
	now         func() time.Time
	save        func(string, stored) error
	denials     []Denial
	verifiedAt  map[string]time.Time
	readAuth    func() ([32]byte, uint64)
	authVersion uint64

	recentLosses            map[string]productLoss
	productDiagnosticScopes map[string]productDiagnosticScope
}

// Open starts disarmed even after a clean restart. Reopening does not recover
// any session or substitute for an explicit local authorization check.
func Open(dir string) (*Store, error) {
	dir = filepath.Clean(dir)
	if !filepath.IsAbs(dir) {
		return nil, ErrUnsafe
	}
	info, err := privateDirectory(dir)
	if err != nil {
		return nil, err
	}
	lock, err := openLock(dir)
	if err != nil {
		return nil, err
	}
	data, err := loadState(dir)
	if err != nil {
		lock.Close()
		return nil, err
	}
	instance, err := newID(24)
	if err != nil {
		lock.Close()
		return nil, err
	}
	return &Store{dir: dir, dirInfo: info, lock: lock, data: data, signal: make(chan struct{}), instance: instance, now: time.Now, save: persist, verifiedAt: make(map[string]time.Time)}, nil
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	s.armed = false
	s.notify()
	return s.lock.Close()
}

// Changes provides a local wakeup only. A wakeup or a stale grant is never
// authoritative: callers must recheck state before serving a protected action.
func (s *Store) Changes() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.signal
}

func (s *Store) notify() {
	close(s.signal)
	if !s.closed {
		s.signal = make(chan struct{})
	}
}

func (s *Store) intact() bool {
	if !s.authCurrent() {
		s.disarm()
		return false
	}
	return s.storageIntact()
}

func (s *Store) storageIntact() bool {
	if s.poisoned || s.closed {
		return false
	}
	d, err := privateDirectory(s.dir)
	if err == nil && os.SameFile(d, s.dirInfo) {
		disk, e := loadState(s.dir)
		if e == nil && statesEqual(s.data, disk) {
			return true
		}
	}
	s.poisoned = true
	s.armed = false
	s.notify()
	return false
}

func (s *Store) disarm() {
	s.recentLosses = nil
	if s.armed {
		s.armed = false
		s.notify()
	}
}

func (s *Store) active(now time.Time) bool {
	if brokenClock(now) {
		s.disarm()
		return false
	}
	return s.intact() && s.armed && !s.data.Frozen
}

func (s *Store) change(action, id string, modify func(*stored, time.Time) error) error {
	return s.record(action, id, "", "", modify)
}
func (s *Store) record(action, id, operation, result string, modify func(*stored, time.Time) error) error {
	if !s.intact() {
		return ErrUnsafe
	}
	return s.commit(action, id, operation, result, modify)
}

func (s *Store) commit(action, id, operation, result string, modify func(*stored, time.Time) error) error {
	// The caller holds s.mu across validation, durable storage, and publication.
	now := s.now().UTC()
	if brokenClock(now) {
		s.disarm()
		return ErrUnsafe
	}
	if s.data.Revision == ^uint64(0) {
		return ErrUnsafe
	}
	next := s.data
	next.Devices = maps.Clone(s.data.Devices)
	next.Invites = maps.Clone(s.data.Invites)
	next.Audit = slices.Clone(s.data.Audit)
	next.Recovery = cloneRecovery(s.data.Recovery)
	if err := modify(&next, now); err != nil {
		return err
	}
	for ref, inv := range next.Invites {
		if !inv.currentSponsor(&next) {
			delete(next.Invites, ref)
		}
	}
	if next.Frozen {
		next.Resume = false
	}
	next.Revision++
	cutoff := now.Add(-30 * 24 * time.Hour)
	next.Audit = slices.DeleteFunc(next.Audit, func(e Event) bool { return e.At.Before(cutoff) })
	if len(next.Audit) >= maxAudit {
		next.Audit = next.Audit[len(next.Audit)-maxAudit+1:]
	}
	if len(id) > 12 {
		id = id[:12]
	}
	next.Audit = append(next.Audit, Event{At: now, Action: action, DeviceRef: id, Revision: next.Revision, OperationID: operation, Result: result})
	if err := s.save(s.dir, next); err != nil {
		s.poisoned = true
		s.armed = false
		s.notify()
		return ErrUnsafe
	}
	s.data = next
	s.notify()
	return nil
}

// LocalRecheck is supplied by a trusted local control adapter. This package
// does not turn network location, a client header, or an existing session
// into administrator approval. There is no production adapter in this slice.
type LocalRecheck func(context.Context, string) error

type Admin struct {
	store   *Store
	recheck LocalRecheck
}

func NewAdmin(s *Store, recheck LocalRecheck) *Admin { return &Admin{s, recheck} }

func (a *Admin) confirmed(ctx context.Context, op string) bool {
	if a == nil || a.store == nil {
		return false
	}
	ok := a.recheck != nil && ctx.Err() == nil && a.recheck(ctx, op) == nil && ctx.Err() == nil
	if !ok {
		a.store.mu.Lock()
		a.store.recordDenied("local-"+op, "", "local-reauth-required")
		a.store.mu.Unlock()
	}
	return ok
}

// lockConfirmed reauthenticates outside the trust lock, then returns the
// locked store. A grant must still refer to the checked state, including
// after a freeze and thaw. A withdrawal can only tighten current permissions.
func (a *Admin) lockConfirmed(ctx context.Context, op string, grant bool) *Store {
	if a == nil || a.store == nil || ctx == nil {
		return nil
	}
	s := a.store
	before := s.Changes()
	if !a.confirmed(ctx, op) {
		return nil
	}
	s.mu.Lock()
	if ctx.Err() != nil || grant && before != s.signal {
		s.mu.Unlock()
		return nil
	}
	return s
}

func (a *Admin) Arm(ctx context.Context) error {
	s := a.lockConfirmed(ctx, "arm", true)
	if s == nil {
		return ErrDenied
	}
	defer s.mu.Unlock()
	if !s.intact() || brokenClock(s.now()) {
		return ErrUnsafe
	}
	if s.data.Frozen {
		return ErrDenied
	}
	s.armed = true
	s.notify()
	return nil
}

func (a *Admin) Freeze(ctx context.Context) error {
	if !a.confirmed(ctx, "freeze") {
		return ErrDenied
	}
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disarm()
	return s.change("freeze", "", func(n *stored, _ time.Time) error {
		if n.Epoch == ^uint64(0) {
			return ErrUnsafe
		}
		n.Epoch++
		n.Frozen = true
		clear(n.Invites)
		return nil
	})
}

func (a *Admin) Thaw(ctx context.Context) error {
	s := a.lockConfirmed(ctx, "thaw", true)
	if s == nil {
		return ErrDenied
	}
	defer s.mu.Unlock()
	// Thawing never arms the process or restores a previous session.
	s.disarm()
	return s.change("thaw", "", func(n *stored, _ time.Time) error {
		if !n.Frozen {
			return ErrDenied
		}
		if n.Epoch == ^uint64(0) {
			return ErrUnsafe
		}
		n.Epoch++
		n.Frozen = false
		return nil
	})
}

func (a *Admin) Revoke(ctx context.Context, id string) error {
	return a.revoke(ctx, id, "", 0)
}

func (a *Admin) RevokeFromPhone(ctx context.Context, id, actor string, epoch uint64) error {
	if actor == id || !digestPattern.MatchString(actor) || epoch == 0 {
		return ErrDenied
	}
	return a.revoke(ctx, id, actor, epoch)
}

func (a *Admin) revoke(ctx context.Context, id, actor string, epoch uint64) error {
	if !a.confirmed(ctx, "revoke") || !digestPattern.MatchString(id) {
		return ErrDenied
	}
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.change("revoke", id, func(n *stored, _ time.Time) error {
		if actor != "" && (n.Devices[actor].Revoked || ctx.Err() != nil || n.Epoch != epoch) {
			return ErrDenied
		}
		d, ok := n.Devices[id]
		if !ok {
			return ErrDenied
		}
		if d.Revoked {
			return nil
		}
		if d.Generation == ^uint64(0) {
			return ErrUnsafe
		}
		d.Generation++
		d.Revoked = true
		n.Devices[id] = d
		for k, i := range n.Invites {
			if i.Device.ID == id {
				delete(n.Invites, k)
			}
		}
		return nil
	})
}

func (a *Admin) Reset(ctx context.Context) error {
	if !a.confirmed(ctx, "reset") {
		return ErrDenied
	}
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disarm()
	identity, err := newID(24)
	if err != nil {
		return ErrUnsafe
	}
	return s.change("reset", "", func(n *stored, _ time.Time) error {
		if n.Epoch == ^uint64(0) {
			return ErrUnsafe
		}
		for id, d := range n.Devices {
			if d.Generation == ^uint64(0) {
				return ErrUnsafe
			}
			d.Generation++
			d.Revoked = true
			n.Devices[id] = d
		}
		clear(n.Invites)
		n.Epoch++
		n.Frozen = true
		n.Identity = identity
		n.Recovery = nil
		return nil
	})
}

type Status struct {
	Frozen     bool
	Armed      bool
	Revision   uint64
	Authorized int
	Revoked    int
	Audit      []Event
}

func (a *Admin) Status(ctx context.Context) (Status, error) {
	if !a.confirmed(ctx, "status") {
		return Status{}, ErrDenied
	}
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.intact() {
		return Status{}, ErrUnsafe
	}
	out := Status{Frozen: s.data.Frozen, Armed: s.armed && !brokenClock(s.now()), Revision: s.data.Revision, Audit: slices.Clone(s.data.Audit)}
	for _, d := range s.data.Devices {
		if d.Revoked {
			out.Revoked++
		} else {
			out.Authorized++
		}
	}
	return out, nil
}

// Permit is a short-lived in-process capability, with an identity, boot
// instance, authorization epoch and per-device generation. It is not a token
// to serialize or accept from a client.
type Permit struct {
	id, identity, instance, issuer, subject string
	epoch, generation                       uint64
	until                                   time.Time
}

// PermitAfterDeviceProof must be called only by a trusted protocol adapter
// after Access and fresh Keystore proof have been verified. It additionally
// checks their binding against current local authority.
func (s *Store) PermitAfterDeviceProof(id string, p Principal) (Permit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.permitLocked(id, p)
}

func (s *Store) permitLocked(id string, p Principal) (Permit, error) {
	now := s.now().UTC()
	if !s.active(now) || !validPrincipal(p, now) {
		s.recordDenied("session", id, "unavailable-or-expired")
		return Permit{}, ErrDenied
	}
	d, ok := s.data.Devices[id]
	if !ok || d.Revoked || d.Issuer != p.Issuer || d.Subject != p.Subject {
		s.recordDenied("session", id, "binding-denied")
		return Permit{}, ErrDenied
	}
	s.verifiedAt[id] = now
	until := earlier(p.Expiry, now.Add(5*time.Minute))
	return Permit{id, s.data.Identity, s.instance, p.Issuer, p.Subject, s.data.Epoch, d.Generation, until}, nil
}

func (s *Store) Allows(p Permit, action, target string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if reason := s.requestDenialLocked(p, action, target); reason != "" {
		s.recordDenied("request", p.id, reason)
		return false
	}
	return true
}

// CanReadSnapshot filters optional list entries after the explicit request
// was authorized. Hidden entries are not separate client requests. Callers
// must still use Allows for every target requested by the client.
func (s *Store) CanReadSnapshot(p Permit, target string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requestDenialLocked(p, ReadSnapshot, target) == ""
}

func (s *Store) requestDenialLocked(p Permit, action, target string) string {
	now := s.now()
	if !s.active(now) || !now.Before(p.until) || p.instance != s.instance || p.identity != s.data.Identity ||
		p.epoch != s.data.Epoch {
		return "stale-or-unavailable"
	}
	d, ok := s.data.Devices[p.id]
	if !ok || d.Revoked || p.generation != d.Generation || p.issuer != d.Issuer || p.subject != d.Subject {
		return "binding-denied"
	}
	if action != ReadSnapshot || !validDeviceRole(d.Role, d.Scope, d.Maintenance) || !slices.Contains(d.Scope, target) {
		return "insufficient-scope"
	}
	return ""
}

func newID(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hash(s string) string {
	v := sha256.Sum256([]byte(s))
	return hex.EncodeToString(v[:])
}

func exact(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
func validSubject(x string) bool {
	return x != "" && len(x) <= 256 && strings.TrimSpace(x) == x && !strings.ContainsAny(x, "\r\n\x00")
}
func validPrincipal(p Principal, now time.Time) bool {
	return issuerPattern.MatchString(p.Issuer) && validSubject(p.Subject) && now.Before(p.Expiry)
}
func validLabel(x string) bool {
	return x != "" && len(x) <= 96 && utf8.ValidString(x) && strings.TrimSpace(x) == x &&
		!strings.ContainsFunc(x, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}
func parseKey(s string) (*ecdsa.PublicKey, string, error) {
	if len(s) < 80 || len(s) > 160 {
		return nil, "", ErrInvalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || base64.RawURLEncoding.EncodeToString(raw) != s {
		return nil, "", ErrInvalid
	}
	k, err := x509.ParsePKIXPublicKey(raw)
	if err != nil {
		return nil, "", ErrInvalid
	}
	ec, ok := k.(*ecdsa.PublicKey)
	if !ok || ec.Curve.Params().Name != "P-256" {
		return nil, "", ErrInvalid
	}
	return ec, hash(string(raw)), nil
}
func scopeOK(x []string) bool {
	if len(x) < 1 || len(x) > 16 || !slices.IsSorted(x) {
		return false
	}
	for i, v := range x {
		if !idPattern.MatchString(v) || (i != 0 && x[i-1] == v) {
			return false
		}
	}
	return true
}

func validState(s stored) bool {
	if s.Version != 1 || s.Revision == 0 || s.Epoch == 0 || !idPattern.MatchString(s.Identity) ||
		(s.AuthGeneration != "" && !digestPattern.MatchString(s.AuthGeneration)) ||
		(s.Resume && (s.Frozen || s.AuthGeneration == "" || len(s.Devices) == 0)) ||
		(s.AuthGeneration == missingAuth && (!s.Frozen || s.Recovery != nil)) ||
		s.Devices == nil || s.Invites == nil || len(s.Devices) > maxDevices || len(s.Invites) > maxInvites ||
		len(s.Audit) > maxAudit || (s.Frozen && len(s.Invites) != 0) || !validRecovery(s.Recovery) {
		return false
	}
	for id, d := range s.Devices {
		_, derived, e := parseKey(d.PublicKey)
		if e != nil || id != d.ID || d.ID != derived || !issuerPattern.MatchString(d.Issuer) || !validSubject(d.Subject) ||
			!validLabel(d.Alias) || !scopeOK(d.Scope) || !validDeviceRole(d.Role, d.Scope, d.Maintenance) || d.Generation == 0 || d.RegisteredAt.IsZero() {
			return false
		}
	}
	for id, i := range s.Invites {
		if !digestPattern.MatchString(id) || !validInvite(i, s.Epoch) || !i.currentSponsor(&s) {
			return false
		}
		if i.Device.ID != "" && (i.Claim.Ref != id || i.Claim.TrustIdentity != s.Identity) {
			return false
		}
	}
	var last uint64
	for _, e := range s.Audit {
		if e.At.IsZero() || e.Revision <= last || e.Revision > s.Revision || len(e.DeviceRef) > 12 || !idPattern.MatchString(e.Action) ||
			(e.OperationID != "" || e.Result != "") && (!idPattern.MatchString(e.OperationID) || !idPattern.MatchString(e.Result)) {
			return false
		}
		last = e.Revision
	}
	return true
}
