package outbound

import (
	"context"
	"errors"
	"sync"
	"time"
)

var errFixedAdmission = errors.New("fixed diagnostic admission unavailable")

const fixedAdmissionLimit = 1500 * time.Millisecond
const fixedAdmissionMaxDependencies = 8

// This is a deliberately unmounted owner-side primitive. An owner must
// register exact objects and all their required dependencies, not tag-based
// lookups. Do not attach a stock dialer or a legacy measurement queue here:
// the callback must complete all work synchronously on its pinned objects.
type fixedAdmissionOwner struct {
	active   *fixedAdmissionRun
	draining bool
	version  uint64
}

// The local owner attests immutable identity and fully known static
// dependencies at registration. This guard cannot discover dynamic detours.
type fixedAdmissionGraph struct {
	node         *fixedAdmissionOwner
	generation   uint64
	destination  [32]byte
	complete     bool
	dependencies []fixedAdmissionDependency
}

type fixedAdmissionDependency struct {
	owner   *fixedAdmissionOwner
	version uint64
}

// A single registry owns the short state transitions for an entire graph.
// It never holds mu across a worker callback, blocking drain or I/O.
type fixedAdmissionRegistry struct {
	mu     sync.Mutex
	owners map[*fixedAdmissionOwner]struct{}
}

type fixedAdmissionRun struct {
	cancel context.CancelFunc
}

func (m *fixedAdmissionRegistry) register(version uint64) *fixedAdmissionOwner {
	if version == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.owners == nil {
		m.owners = make(map[*fixedAdmissionOwner]struct{})
	}
	obj := &fixedAdmissionOwner{version: version}
	m.owners[obj] = struct{}{}
	return obj
}

// retire marks the old instance permanently unavailable for new admissions.
// False means the owner must defer publishing/reusing or closing anything
// affected until an active callback drains and this call returns true.
// No global lock may be held by the caller while waiting for drain.
func (m *fixedAdmissionRegistry) retire(obj *fixedAdmissionOwner) bool {
	m.mu.Lock()
	if _, ok := m.owners[obj]; !ok {
		m.mu.Unlock()
		return false
	}
	obj.draining = true
	if pending := obj.active; pending != nil {
		m.mu.Unlock()
		pending.cancel()
		return false
	}
	delete(m.owners, obj)
	m.mu.Unlock()
	return true
}

func (m *fixedAdmissionRegistry) admit(parent context.Context, approved fixedAdmissionGraph,
	generation uint64, destination [32]byte, use func(context.Context) error) error {
	if parent == nil || parent.Err() != nil || use == nil ||
		!approved.complete || approved.node == nil || generation == 0 ||
		generation != approved.generation || destination == ([32]byte{}) ||
		destination != approved.destination || len(approved.dependencies) > fixedAdmissionMaxDependencies {
		return errFixedAdmission
	}
	participants := make([]fixedAdmissionDependency, 1, 1+len(approved.dependencies))
	participants[0] = fixedAdmissionDependency{owner: approved.node, version: generation}
	participants = append(participants, approved.dependencies...)
	ctx, cancel := context.WithTimeout(parent, fixedAdmissionLimit)
	defer cancel()
	run := &fixedAdmissionRun{cancel: cancel}
	m.mu.Lock()
	seen := make(map[*fixedAdmissionOwner]bool, len(participants))
	for _, d := range participants {
		if _, ok := m.owners[d.owner]; !ok || seen[d.owner] || d.version == 0 ||
			d.owner.version != d.version || d.owner.draining || d.owner.active != nil ||
			ctx.Err() != nil {
			m.mu.Unlock()
			return errFixedAdmission
		}
		seen[d.owner] = true
	}
	// Linearization: retirement either already excludes this graph, or must
	// cancel and wait for its admissions to finish before publishing anything.
	for _, d := range participants {
		d.owner.active = run
	}
	m.mu.Unlock()
	// Keep participants pinned until the trusted synchronous callback exits,
	// even if retirement or cancellation races the actual effect. The native
	// transport must honor cancellation at its first-I/O boundary; this guard
	// cannot make a context-unaware stock transport safe.
	success := false
	defer func() {
		if !success {
			m.release(participants, run)
		}
	}()
	if ctx.Err() != nil || use(ctx) != nil {
		return errFixedAdmission
	}
	m.mu.Lock()
	valid := ctx.Err() == nil
	for _, d := range participants {
		valid = valid && !d.owner.draining && d.owner.active == run
		d.owner.active = nil
	}
	m.mu.Unlock()
	success = true
	if !valid {
		return errFixedAdmission
	}
	return nil
}

func (m *fixedAdmissionRegistry) release(participants []fixedAdmissionDependency, run *fixedAdmissionRun) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range participants {
		if d.owner.active == run {
			d.owner.active = nil
		}
	}
}
