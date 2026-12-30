//go:build linux

package runtime

import (
	"context"
	json "encoding/json/v2"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/unix"
	"wayfinder/internal/ports"
	"wayfinder/internal/remote"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/productwrite"
	"wayfinder/internal/remote/trustprep"
	"wayfinder/internal/strictproxy"
)

const maxStrictWriteGraph = 64 << 10

var strictWriteOpaque = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var strictWriteAudience = regexp.MustCompile(`^[a-f0-9]{64}$`)
var strictWriteActive atomic.Bool // one writer owns the local guarded manager/ledger lifecycle

// OpenProductStrictWrite attaches only to the strict manager and authorization
// Store already running in the privileged process. It creates neither a route
// nor a listener, does not install any module and never initializes a journal
// or authority. Close the returned writer before closing the Store or Hub.
func OpenProductStrictWrite(ctx context.Context, opt ProductStrictWriteOptions) (*productwrite.Service, error) {
	return openProductStrictWrite(ctx, opt, nil, nil)
}

// A combined owner can bind a catalogue and its transaction engine to one
// validated read of the approval file. Never reopen the path between them.
func openProductStrictWrite(ctx context.Context, opt ProductStrictWriteOptions, pinned *strictWriteGraph, verifier *atomic.Pointer[remote.Access]) (*productwrite.Service, error) {
	if !opt.Explicit || ctx == nil || ctx.Err() != nil || os.Geteuid() != 0 || opt.Hub == nil || opt.Trust == nil {
		return nil, changeplan.ErrOff
	}
	if wake := opt.Trust.Changes(); wake == nil {
		return nil, changeplan.ErrOff
	} else {
		select {
		case <-wake:
			return nil, changeplan.ErrOff
		default:
		}
	}
	if !strictWriteOpaque.MatchString(opt.RouterID) {
		return nil, changeplan.ErrInvalid
	}
	// The combined service recovers its journal before configuring Access.
	// Until it supplies the verifier only local rollback is possible.
	if verifier == nil {
		access, err := remote.NewAccess(opt.AccessIssuer, opt.AccessAudience)
		if err != nil || !strictWriteAudience.MatchString(opt.AccessAudience) {
			return nil, changeplan.ErrInvalid
		}
		verifier = new(atomic.Pointer[remote.Access])
		verifier.Store(access)
	}
	if pinned == nil {
		graph, err := loadStrictWriteGraph(opt.ApprovalFile)
		if err != nil {
			return nil, err
		}
		pinned = &graph
	}
	journal, err := openStrictWriteOwnerDirectory(opt.JournalDir, true)
	if err != nil {
		return nil, changeplan.ErrStore
	}
	defer unix.Close(journal)
	if ctx.Err() != nil {
		return nil, changeplan.ErrOff
	}
	if !strictWriteActive.CompareAndSwap(false, true) {
		return nil, changeplan.ErrUnavailable
	}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { strictWriteActive.Store(false) }) }
	backend, err := strictproxy.NewProductMaintenanceBackend(ports.WithHub(ctx, opt.Hub), strictproxy.ProductMaintenanceOptions{
		Explicit: true, Approvals: pinned.approvals,
	})
	if err != nil {
		release()
		return nil, err
	}
	opts := productwrite.Options{
		Explicit: true, RouterID: opt.RouterID, JournalDir: opt.JournalDir, Trust: opt.Trust,
		Verify: func(ctx context.Context, raw string) (trustprep.Principal, error) {
			access := verifier.Load()
			if access == nil {
				return trustprep.Principal{}, changeplan.ErrDenied
			}
			p, err := access.Verify(ctx, raw)
			if err != nil {
				return trustprep.Principal{}, changeplan.ErrDenied
			}
			return trustprep.Principal{Issuer: p.Issuer, Subject: p.Subject, Expiry: p.Expiry}, nil
		},
		CurrentProof: func(ctx context.Context, key string, p trustprep.Principal) (productwrite.ProofBinding, error) {
			public, generation, err := opt.Trust.CurrentDeviceProofBinding(ctx, key, p)
			return productwrite.ProofBinding{PublicKey: public, Generation: generation}, err
		},
		Backend: backend,
		StopBackend: func() error {
			backend.Close()
			release()
			return nil
		},
		Targets: pinned.targets,
	}
	core, err := productwrite.Open(ctx, opts)
	if err != nil {
		backend.Close()
		release()
		return nil, err
	}
	return core, nil
}

type strictWriteGraph struct {
	targets   []productwrite.Target
	approvals []strictproxy.ProductExitApproval
}

// The read-only catalogue and the writer share only the owner-approved graph
// grammar. Each write target and its choices are mapped together from that
// immutable file; callers cannot supply an alternate mapping to either layer.
func parseStrictWriteGraph(data []byte) (strictWriteGraph, error) {
	var in []previewTarget
	if len(data) == 0 || len(data) > maxStrictWriteGraph ||
		json.Unmarshal(data, &in, json.RejectUnknownMembers(true)) != nil || len(in) == 0 || len(in) > 8 {
		return strictWriteGraph{}, changeplan.ErrInvalid
	}
	var out strictWriteGraph
	localIDs := make(map[string]bool)
	remoteIDs := make(map[string]bool)
	for _, t := range in {
		if !strictWriteOpaque.MatchString(t.RemoteID) || t.RemoteID == "catalog" || !strictWriteOpaque.MatchString(t.LocalID) ||
			localIDs[t.LocalID] || remoteIDs[t.RemoteID] || len(t.Choices) < 2 || len(t.Choices) > 16 {
			return strictWriteGraph{}, changeplan.ErrInvalid
		}
		localIDs[t.LocalID], remoteIDs[t.RemoteID] = true, true
	}
	for _, t := range in {
		if localIDs[t.RemoteID] {
			return strictWriteGraph{}, changeplan.ErrInvalid
		}
		a := strictproxy.ProductExitApproval{DeviceID: t.LocalID}
		r := productwrite.Target{RemoteID: t.RemoteID, LocalID: t.LocalID}
		seen := make(map[string]bool)
		for _, c := range t.Choices {
			// Internal object names must not double as public choice IDs.
			if !strictWriteOpaque.MatchString(c.ID) || seen[c.ID] || localIDs[c.ID] {
				return strictWriteGraph{}, changeplan.ErrInvalid
			}
			seen[c.ID] = true
			r.Choices = append(r.Choices, c.ID)
			a.Choices = append(a.Choices, strictproxy.ProductExitChoice{
				ID: c.ID, Exit: c.Exit, RequiredHops: c.RequiredHops, ExpectedIPv4: c.ExpectedIPv4,
			})
		}
		out.targets, out.approvals = append(out.targets, r), append(out.approvals, a)
	}
	return out, nil
}

// Traverse descriptor-relative with no symlinks. A root-owned leaf alone is
// insufficient if an unprivileged principal can replace its parent directory.
func openStrictWriteOwnerDirectory(path string, private bool) (int, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || len(path) > 4096 || path == "/" {
		return -1, changeplan.ErrStore
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return -1, changeplan.ErrStore
	}
	safe := func(fd int, private bool) bool {
		var st unix.Stat_t
		return unix.Fstat(fd, &st) == nil && st.Uid == 0 && st.Mode&unix.S_IFMT == unix.S_IFDIR &&
			st.Mode&0022 == 0 && (!private || st.Mode&0777 == 0700)
	}
	if !safe(fd, false) {
		unix.Close(fd)
		return -1, changeplan.ErrStore
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for index, name := range parts {
		next, e := unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		unix.Close(fd)
		if e != nil {
			return -1, changeplan.ErrStore
		}
		if !safe(next, private && index == len(parts)-1) {
			unix.Close(next)
			return -1, changeplan.ErrStore
		}
		fd = next
	}
	return fd, nil
}

func loadStrictWriteGraph(path string) (strictWriteGraph, error) {
	raw, err := readRemoteOwnerFile(path)
	if err != nil {
		return strictWriteGraph{}, err
	}
	return parseStrictWriteGraph(raw)
}

func readRemoteOwnerFile(path string) ([]byte, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || len(path) > 4096 {
		return nil, changeplan.ErrStore
	}
	parent, err := openStrictWriteOwnerDirectory(filepath.Dir(path), false)
	if err != nil {
		return nil, err
	}
	defer unix.Close(parent)
	fd, err := unix.Openat(parent, filepath.Base(path), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, changeplan.ErrStore
	}
	file := os.NewFile(uintptr(fd), "strict-write-private-graph")
	defer file.Close()
	var before, after unix.Stat_t
	if unix.Fstat(fd, &before) != nil || before.Uid != 0 || before.Nlink != 1 || before.Mode&unix.S_IFMT != unix.S_IFREG ||
		(before.Mode&0777 != 0600 && before.Mode&0777 != 0400) || before.Size <= 0 || before.Size > maxStrictWriteGraph {
		return nil, changeplan.ErrStore
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxStrictWriteGraph+1))
	if err != nil || int64(len(raw)) != before.Size || unix.Fstat(fd, &after) != nil ||
		after.Ctim != before.Ctim || after.Mtim != before.Mtim || after.Mode != before.Mode || after.Nlink != before.Nlink {
		return nil, changeplan.ErrStore
	}
	return raw, nil
}
