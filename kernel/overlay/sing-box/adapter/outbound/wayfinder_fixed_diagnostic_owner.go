package outbound

import (
	"context"
	"errors"

	"github.com/sagernet/sing-box/adapter"
)

var errFixedAdmissionDraining = errors.New("fixed diagnostic lease is draining; retry local lifecycle operation")

// Only a locally reviewed, fixed leaf can implement this private interface.
// No stock outbound, detour, endpoint or selector implements it. The leaf
// must own a cancel-aware single operation and a closed dependency graph.
// Explicit leaf support is necessary: Dependencies() alone does not prove
// that an implementation cannot resolve or mutate another route internally.
type fixedDiagnosticLeaf interface {
	adapter.Outbound
	wayfinderFixedDiagnosticSeal() [32]byte
	wayfinderFixedDiagnosticHEAD(context.Context) (int, error)
}

type fixedManagerRecord struct {
	graph fixedAdmissionGraph
	leaf  fixedDiagnosticLeaf
}

type fixedManagerApproval struct {
	manager *Manager
	record  *fixedManagerRecord
}

// Caller holds access. Called only after successful publication of a native
// outbound, never for the endpoint/default fallback path.
func (m *Manager) publishFixedDiagnosticLocked(tag string, out adapter.Outbound) {
	leaf, ok := out.(fixedDiagnosticLeaf)
	if !ok || len(out.Dependencies()) != 0 || m.fixedDiagnosticClosing ||
		m.fixedDiagnosticGeneration == ^uint64(0) {
		return
	}
	seal := leaf.wayfinderFixedDiagnosticSeal()
	if seal == ([32]byte{}) {
		return
	}
	if m.fixedDiagnosticOwners == nil {
		m.fixedDiagnosticOwners = make(map[string]*fixedManagerRecord)
	}
	m.fixedDiagnosticGeneration++
	version := m.fixedDiagnosticGeneration
	m.fixedDiagnosticOwners[tag] = &fixedManagerRecord{
		graph: fixedAdmissionGraph{node: m.fixedDiagnosticRegistry.register(version),
			generation: version, destination: seal, complete: true},
		leaf: leaf,
	}
}

func (m *Manager) retireFixedDiagnosticLocked(tag string) bool {
	record := m.fixedDiagnosticOwners[tag]
	if record == nil {
		return true
	}
	if !m.fixedDiagnosticRegistry.retire(record.graph.node) {
		return false
	}
	delete(m.fixedDiagnosticOwners, tag)
	return true
}

func (m *Manager) closeFixedDiagnosticsLocked() bool {
	m.fixedDiagnosticClosing = true
	m.fixedDiagnosticReady = false
	drained := true
	for tag := range m.fixedDiagnosticOwners {
		if !m.retireFixedDiagnosticLocked(tag) {
			drained = false
		}
	}
	return drained
}

// Callable only within the native owner package. Persistent approvals must
// bind the actual creation generation and seal; this opaque binding is not
// serialized or resolvable by a remote tag.
func (m *Manager) fixedDiagnosticApproval(tag string, generation uint64, seal [32]byte) (fixedManagerApproval, error) {
	m.access.RLock()
	defer m.access.RUnlock()
	record := m.fixedDiagnosticOwners[tag]
	if !m.fixedDiagnosticReady || m.fixedDiagnosticClosing ||
		record == nil || record.graph.generation != generation || record.graph.destination != seal {
		return fixedManagerApproval{}, errFixedAdmission
	}
	return fixedManagerApproval{manager: m, record: record}, nil
}

func (m *Manager) measureFixedDiagnostic(ctx context.Context, a fixedManagerApproval) (int, error) {
	if a.manager != m || a.record == nil {
		return 0, errFixedAdmission
	}
	graph := a.record.graph
	status := 0
	err := m.fixedDiagnosticRegistry.admit(ctx, graph, graph.generation, graph.destination, func(ctx context.Context) error {
		value, err := a.record.leaf.wayfinderFixedDiagnosticHEAD(ctx)
		if err != nil || value < 200 || value >= 300 {
			return errFixedAdmission
		}
		status = value
		return nil
	})
	if err != nil {
		return 0, errFixedAdmission
	}
	return status, nil
}
