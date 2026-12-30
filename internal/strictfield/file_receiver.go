package strictfield

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"

	"wayfinder/internal/httpserver"
	"wayfinder/internal/strictchecks"
)

const maxFileRounds = 32

var errFileConfiguration = errors.New("protected file intake unavailable")

var (
	plainName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$")
	reserved  = regexp.MustCompile("^(?:CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])(?:[.]|$)")
	runID     = regexp.MustCompile("^[A-Za-z0-9_-]{32}$")
	targetID  = regexp.MustCompile("^[a-f0-9]{32}$")
	utcZ      = regexp.MustCompile("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}([.][0-9]{1,9})?Z$")
)

// FileBinding is independently recorded by the trusted file witness. The
// query and the file itself never supply the expected digest or ingress.
type FileBinding struct {
	Target string
	Scope  strictchecks.ReceiptScope
	Bound  time.Time
	Digest [sha256.Size]byte
}

// FileWitness returns the current binding only from protected intake. A second
// lookup after reading the file must report the same live binding. Callers must
// not implement it by filling in proof from the query or a neighboring file.
type FileWitness interface {
	FieldFileBinding(context.Context, httpserver.FieldRoundQuery) (FileBinding, bool)
}

type fileLifecycle struct {
	callbacks httpserver.FieldFileRoundCallbacks
}

type fileRound struct {
	authority *fileLifecycle
	deadline  time.Time
	busy      bool
	retired   bool
	issued    bool
	binding   FileBinding
	identity  os.FileInfo
}

// FileReceiver is a local read-only implementation of the existing file role.
// It does not create or share gateway or endpoint authority. Its private root
// and independently trusted witness are supplied only by the startup assembler.
// No path, clock, or witness is accepted from an HTTP request or report.
type FileReceiver struct {
	root     *os.Root
	name     string
	witness  FileWitness
	now      func() time.Time
	withdraw func(httpserver.FieldRoundQuery)

	mu        sync.Mutex
	rounds    map[httpserver.FieldRoundQuery]*fileRound
	latest    time.Time
	closed    bool
	managed   bool
	authority *fileLifecycle
}

var _ httpserver.FieldFileSource = (*FileReceiver)(nil)

// NewFileReceiver takes ownership of root on success only. withdraw must
// invalidate an already-published proof for exactly the supplied query in the
// assembler; it is synchronous and called outside locks. A nil now uses the
// local time source. At most 32 live, in-flight or retired slots are retained.
func NewFileReceiver(root *os.Root, name string, witness FileWitness, now func() time.Time, withdraw func(httpserver.FieldRoundQuery)) (*FileReceiver, error) {
	if root == nil || !plainName.MatchString(name) || strings.HasSuffix(name, ".") || reserved.MatchString(strings.ToUpper(name)) ||
		!witnessPresent(witness) || withdraw == nil {
		return nil, errFileConfiguration
	}
	if now == nil {
		now = time.Now
	}
	return &FileReceiver{
		root: root, name: name, witness: witness, now: now, withdraw: withdraw,
		rounds: make(map[httpserver.FieldRoundQuery]*fileRound),
	}, nil
}

// BindFieldFileLifecycle connects a private receiver to one scoped store
// registration. The source-local mutex is never held across a store callback.
func (r *FileReceiver) BindFieldFileLifecycle(c httpserver.FieldFileRoundCallbacks) (func(), error) {
	if r == nil || c.Allow == nil || c.Withdraw == nil {
		return nil, errFileConfiguration
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.authority != nil || len(r.rounds) != 0 {
		return nil, errFileConfiguration
	}
	lease := &fileLifecycle{callbacks: c}
	r.managed, r.authority = true, lease
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.authority == lease {
			clear(r.rounds)
			r.authority = nil
		}
	}, nil
}

func (r *FileReceiver) admission(q httpserver.FieldRoundQuery) (*fileLifecycle, bool) {
	r.mu.Lock()
	a, managed, closed := r.authority, r.managed, r.closed
	r.mu.Unlock()
	if closed || (managed && a == nil) {
		return nil, false
	}
	return a, a == nil || a.callbacks.Allow(q)
}

func (r *FileReceiver) notifyRetired(q httpserver.FieldRoundQuery, a *fileLifecycle, issued bool) {
	if a != nil {
		a.callbacks.Withdraw(q)
	}
	if issued {
		r.withdraw(q)
	}
}

func witnessPresent(witness FileWitness) bool {
	if witness == nil {
		return false
	}
	v := reflect.ValueOf(witness)
	switch v.Kind() {
	case reflect.Pointer, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan, reflect.Interface:
		return !v.IsNil()
	default:
		return true
	}
}

func checkedTime(s string) time.Time {
	if !utcZ.MatchString(s) {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

func roundTimes(q httpserver.FieldRoundQuery) (start, deadline time.Time, valid bool) {
	b := q.Owner
	if len(q.Target) == 0 || len(q.Target) > 96 || b.Principal == "" || len(b.Principal) > 200 ||
		b.ActiveNode == "" || len(b.ActiveNode) > 200 || b.Device == "" || len(b.Device) > 200 ||
		b.LeaseGeneration == 0 || q.Run.Environment != strictchecks.Field ||
		!runID.MatchString(q.Run.RunID) || !targetID.MatchString(q.Run.TargetID) {
		return start, deadline, false
	}
	start, deadline = checkedTime(q.Run.StartedAt), checkedTime(q.Run.Deadline)
	return start, deadline, !start.IsZero() && deadline.After(start) && deadline.Sub(start) <= strictchecks.MaxWindow
}

func validBinding(q httpserver.FieldRoundQuery, b FileBinding, start, deadline, now time.Time) bool {
	return b.Target == q.Target && b.Scope.Run == q.Run && b.Scope.Owner == q.Owner &&
		b.Scope.Ingress != ([16]byte{}) && b.Scope.IngressEpoch != nil && b.Scope.Exchange != ([32]byte{}) &&
		b.Digest != ([sha256.Size]byte{}) && !b.Bound.IsZero() && !b.Bound.Before(start) &&
		!b.Bound.After(now) && b.Bound.Before(deadline)
}

func sameBinding(a, b FileBinding) bool {
	return a.Target == b.Target && a.Scope == b.Scope && a.Bound.Equal(b.Bound) && a.Digest == b.Digest
}

// observeClock is called under mu with a timestamp taken outside the lock.
// Keep the high-water mark: a wall-clock reversal cannot revive an old slot.
func (r *FileReceiver) observeClock(t time.Time) bool {
	if t.Before(r.latest) {
		return false
	}
	r.latest = t
	for q, s := range r.rounds {
		if !s.busy && !t.Before(s.deadline) {
			delete(r.rounds, q)
		}
	}
	return true
}

func (r *FileReceiver) begin(q httpserver.FieldRoundQuery, deadline, now time.Time, a *fileLifecycle) *fileRound {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.authority != a || (r.managed && a == nil) || !r.observeClock(now) {
		return nil
	}
	s := r.rounds[q]
	if s == nil {
		if len(r.rounds) == maxFileRounds {
			return nil
		}
		s = &fileRound{deadline: deadline, authority: a}
		r.rounds[q] = s
	}
	if s.busy || s.retired {
		return nil
	}
	s.busy = true
	return s
}

type intakeResult uint8

const (
	intakeMissing intakeResult = iota
	intakeRejected
	intakeGood
	intakeCancelled
)

func (r *FileReceiver) finish(q httpserver.FieldRoundQuery, s *fileRound, b FileBinding, identity os.FileInfo, now time.Time, result intakeResult) (bool, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer func() { s.busy = false }()
	if r.closed || s.retired || r.authority != s.authority || r.rounds[q] != s {
		return false, false
	}
	fresh := r.observeClock(now)
	// A newer observation can overtake this read's completion sample.
	// Only elapsed time or a definite invalidation retires an issued file.
	// Continuity is a property of the issued proof, independent of whether
	// this completed observation is fresh enough to publish a receipt.
	if !r.latest.Before(s.deadline) {
		result = intakeRejected
	} else if result == intakeGood && s.issued && (!sameBinding(s.binding, b) || !os.SameFile(s.identity, identity)) {
		result = intakeRejected
	} else if !fresh && result == intakeGood {
		// Suppress the out-of-order receipt without disturbing an issued one.
		result = intakeCancelled
	}
	if result == intakeCancelled {
		if !s.issued {
			delete(r.rounds, q)
		}
		return false, false
	}
	if result != intakeGood {
		if result == intakeMissing && !s.issued {
			delete(r.rounds, q)
			return false, false
		}
		s.retired = true
		notify := s.issued
		s.issued = false
		return false, notify
	}
	if !s.issued {
		s.issued, s.binding, s.identity = true, b, identity
	}
	return true, false
}

// Revoke retires one exact query without accepting a replacement or extending
// its deadline. A lookup pending witness I/O will be discarded on completion.
func (r *FileReceiver) Revoke(q httpserver.FieldRoundQuery) {
	if r == nil {
		return
	}
	start, deadline, valid := roundTimes(q)
	if !valid {
		return
	}
	r.mu.Lock()
	a := r.authority
	r.mu.Unlock()
	now := r.now()
	r.mu.Lock()
	if r.closed || a != r.authority || now.Before(start) || !now.Before(deadline) {
		r.mu.Unlock()
		return
	}
	fresh := r.observeClock(now)
	if !r.latest.Before(deadline) || (!fresh && a == nil && r.rounds[q] == nil) {
		r.mu.Unlock()
		return
	}
	// An explicit request from the same registration is decided by the
	// scoped store, even when a later read already advanced the local clock.
	s := r.rounds[q]
	if s == nil {
		if a != nil {
			// The store may already have reserved this authenticated
			// exchange before its first read. Ask it to retire exactly
			// that reservation; an unknown key consumes no new space.
			r.mu.Unlock()
			r.notifyRetired(q, a, false)
			return
		}
		if r.managed || len(r.rounds) == maxFileRounds {
			// No verified in-flight or accepted standalone entry here.
			// Never evict or close unrelated live slots for this request.
			r.mu.Unlock()
			return
		}
		s = &fileRound{deadline: deadline}
		r.rounds[q] = s
	}
	first, issued := !s.retired, s.issued
	s.retired, s.issued = true, false
	r.mu.Unlock()
	if first || a != nil {
		// Bound callbacks are idempotent. A concurrent repeated call
		// must not return before its store retirement is visible.
		r.notifyRetired(q, a, issued)
	}
}

// Close rejects later or pending reads and releases the owned private root.
// Every proof still retained is withdrawn exactly once.
func (r *FileReceiver) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	type retirement struct {
		query     httpserver.FieldRoundQuery
		authority *fileLifecycle
		issued    bool
	}
	var affected []retirement
	for q, s := range r.rounds {
		if s.issued || (s.authority != nil && !s.retired) {
			affected = append(affected, retirement{q, s.authority, s.issued})
		}
	}
	clear(r.rounds)
	r.mu.Unlock()
	for _, v := range affected {
		r.notifyRetired(v.query, v.authority, v.issued)
	}
	return r.root.Close()
}

func (r *FileReceiver) FieldFile(ctx context.Context, q httpserver.FieldRoundQuery) (httpserver.FieldFileReceipt, bool) {
	none := httpserver.FieldFileReceipt{}
	if r == nil || ctx == nil || ctx.Err() != nil {
		return none, false
	}
	start, deadline, valid := roundTimes(q)
	now := r.now()
	if !valid || now.Before(start) || !now.Before(deadline) {
		return none, false
	}
	authority, allowed := r.admission(q)
	if !allowed {
		return none, false
	}
	s := r.begin(q, deadline, now, authority)
	if s == nil {
		return none, false
	}
	b, ok := r.witness.FieldFileBinding(ctx, q)
	result := intakeMissing
	var raw []byte
	var identity os.FileInfo
	if ok {
		result = intakeRejected
		if validBinding(q, b, start, deadline, r.now()) && ctx.Err() == nil {
			raw, identity, result = r.read()
			if result == intakeGood {
				report, err := strictchecks.ParseTerminal(bytes.NewReader(raw))
				completed := checkedTime(report.CompletedAt)
				if sha256.Sum256(raw) != b.Digest || err != nil ||
					report.Environment != q.Run.Environment || report.RunID != q.Run.RunID ||
					report.TargetID != q.Run.TargetID || report.StartedAt != q.Run.StartedAt ||
					completed.IsZero() || completed.After(b.Bound) || !completed.Before(deadline) {
					result = intakeRejected
				}
				if result == intakeGood && ctx.Err() == nil {
					latest, live := r.witness.FieldFileBinding(ctx, q)
					if !live || !sameBinding(b, latest) {
						result = intakeRejected
					} else if after, err := r.root.Lstat(r.name); err != nil || !fileSnapshot(identity, after) {
						result = intakeRejected
					}
				}
			}
		}
	}
	if ctx.Err() != nil {
		result = intakeCancelled
	}
	emit, notify := r.finish(q, s, b, identity, r.now(), result)
	if notify {
		r.notifyRetired(q, authority, true)
	}
	if !emit || (authority != nil && !authority.callbacks.Allow(q)) {
		return none, false
	}
	return httpserver.FieldFileReceipt{Target: b.Target, Scope: b.Scope, Bound: b.Bound, Raw: raw, Digest: b.Digest}, true
}

func fileSnapshot(a, b os.FileInfo) bool {
	return b.Mode().IsRegular() && os.SameFile(a, b) &&
		a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (r *FileReceiver) read() ([]byte, os.FileInfo, intakeResult) {
	before, err := r.root.Lstat(r.name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, intakeMissing
	}
	if err != nil || !before.Mode().IsRegular() || before.Size() < 1 || before.Size() > strictchecks.MaxImportBytes {
		return nil, nil, intakeRejected
	}
	f, err := openReport(r.root, r.name)
	if err != nil {
		return nil, nil, intakeRejected
	}
	defer f.Close()
	initial, err := f.Stat()
	if err != nil || !fileSnapshot(before, initial) {
		return nil, nil, intakeRejected
	}
	raw, err := io.ReadAll(io.LimitReader(f, strictchecks.MaxImportBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > strictchecks.MaxImportBytes || int64(len(raw)) != initial.Size() {
		return nil, nil, intakeRejected
	}
	final, err := f.Stat()
	if err != nil || !fileSnapshot(initial, final) {
		return nil, nil, intakeRejected
	}
	entry, err := r.root.Lstat(r.name)
	if err != nil || !fileSnapshot(final, entry) {
		return nil, nil, intakeRejected
	}
	return raw, final, intakeGood
}
