package strictproxy

import (
	"bytes"
	"context"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/strictprobe"
)

// Only this fixed, locally provisioned authority may mint dedicated probes.
// Nothing is enabled by loading this package.
func NewLinuxPairLocalOwnerProvider(paths ports.Paths, a PairLinuxAuthority) (PairLocalOwnerProvider, error) {
	// Public production wiring must possess the independently provisioned
	// local capability, not an arbitrary report-to-authority adapter.
	if source, ok := a.(*fixedLocalPairAuthority); !ok || source == nil {
		return nil, errPair
	}
	b, ok := platformBackend(paths).(*linuxBackend)
	if !ok {
		return nil, errUnsupported
	}
	p := &linuxPairProvider{authority: a, capable: pairDeviceCapability}
	p.makePlane = func(d model.StrictDevice) (pairLinuxPlane, error) {
		if !idPattern.MatchString(d.ID) {
			return nil, errPair
		}
		ct, e := exec.LookPath("conntrack")
		if e != nil {
			return nil, errUnsupported
		}
		return &nativePairPlane{b: b, d: d, ct: ct}, nil
	}
	return p, nil
}

type pairLinuxPlane interface {
	prepare(context.Context, PairTopology) error
	clean(context.Context) error
	selectGraph(context.Context, PairTopology) error
	identity() (string, int, bool)
	revoke(context.Context) error
	grant(context.Context, time.Time) error
	renew(context.Context, time.Time, time.Time) error
	stop(context.Context)
}
type linuxPairProvider struct {
	authority PairLinuxAuthority
	capable   func() error
	makePlane func(model.StrictDevice) (pairLinuxPlane, error)
}

func (p *linuxPairProvider) ApprovedTargets(c context.Context, d model.StrictDevice) (PairProbeTargets, error) {
	if c.Err() != nil || p.authority == nil {
		return PairProbeTargets{}, errPair
	}
	return p.authority.ApprovedTargets(c, d)
}
func (p *linuxPairProvider) OpenClosedPair(c context.Context, d model.StrictDevice, r PairRoute, t PairProbeTargets) (PairLocalOwner, error) {
	initial, e := routePair(d.ID, d.Failover, 0)
	graphs, ok := c.Value(compiledPairGraphsKey{}).(compiledPairGraphs)
	if !ok || initial != r || e != nil || d.Paused || !d.UpstreamConfirmed || c.Err() != nil || p.capable == nil || p.capable() != nil {
		return nil, errUnsupported
	}
	cur, e := p.ApprovedTargets(c, d)
	if e != nil || cur != t || t.ID != d.Failover.Target {
		return nil, errPair
	}
	var approval *PairAuthorityApproval
	if source, ok := p.authority.(*fixedLocalPairAuthority); ok {
		approval, e = source.currentApproval(c, d)
		if e != nil || approval.targets != t {
			return nil, errPair
		}
	}
	if len(graphs.graphs[0].KernelJSON) == 0 || len(graphs.graphs[1].KernelJSON) == 0 {
		return nil, errPair
	}
	plane, e := p.makePlane(d)
	if e != nil || plane == nil {
		return nil, errPair
	}
	return &linuxPairDriver{p: p, d: d, t: t, g: graphs, plane: plane, selected: -1, approval: approval, epoch: new(pairDriverEpoch)}, nil
}

// Distinct non-zero-size objects ensure no reuse, including same PID/selection
// after an owned transition. Driver operations are serialized by PairController.
type pairDriverEpoch struct{ _ byte }

type linuxPairDriver struct {
	p                                  *linuxPairProvider
	d                                  model.StrictDevice
	t                                  PairProbeTargets
	g                                  compiledPairGraphs
	plane                              pairLinuxPlane
	closed, prepared, cleaned, retired bool
	selected                           int
	approval                           *PairAuthorityApproval
	epoch                              *pairDriverEpoch
}

func (v *linuxPairDriver) current(c context.Context) bool {
	if c == nil || c.Err() != nil || v.retired || v.p.capable == nil || v.p.capable() != nil {
		return false
	}
	if v.approval != nil {
		source, ok := v.p.authority.(*fixedLocalPairAuthority)
		if !ok {
			return false
		}
		r, e := source.currentApproval(c, v.d)
		return e == nil && r == v.approval && r.targets == v.t
	}
	t, e := v.p.ApprovedTargets(c, v.d)
	return e == nil && t == v.t && c.Err() == nil
}
func (v *linuxPairDriver) which(g PairTopology) int {
	for i, p := range v.g.graphs {
		if p.NamespaceFirewall == g.NamespaceFirewall && bytes.Equal(p.KernelJSON, g.KernelJSON) {
			return i
		}
	}
	return -1
}
func (v *linuxPairDriver) Revoke(c context.Context) error {
	if v.retired {
		return errPair
	}
	v.epoch = new(pairDriverEpoch)
	v.closed = false
	v.cleaned = false
	e := v.plane.revoke(c)
	if e != nil || c.Err() != nil {
		return errPair
	}
	v.closed = true
	return nil
}
func (v *linuxPairDriver) Stop(c context.Context) {
	if v.retired {
		return
	}
	v.epoch = new(pairDriverEpoch)
	v.retired = true
	v.closed = false
	v.prepared = false
	v.cleaned = false
	v.selected = -1
	v.plane.stop(c)
}
func (v *linuxPairDriver) PrepareClosed(c context.Context, g PairTopology) error {
	i := v.which(g)
	if i < 0 || !v.closed || v.prepared || !v.current(c) {
		return errPair
	}
	v.epoch = new(pairDriverEpoch)
	if e := v.plane.prepare(c, g); e != nil {
		return e
	}
	v.prepared = true
	return nil
}
func (v *linuxPairDriver) CleanupClosed(c context.Context) error {
	if !v.closed || !v.prepared || !v.current(c) {
		return errPair
	}
	v.epoch = new(pairDriverEpoch)
	v.selected = -1
	v.cleaned = false
	if e := v.plane.clean(c); e != nil {
		return e
	}
	v.cleaned = true
	return nil
}
func (v *linuxPairDriver) SelectClosed(c context.Context, g PairTopology) error {
	i := v.which(g)
	if i < 0 || !v.closed || !v.cleaned || !v.current(c) {
		return errPair
	}
	v.epoch = new(pairDriverEpoch)
	v.cleaned = false
	if e := v.plane.selectGraph(c, g); e != nil {
		return e
	}
	v.selected = i
	return nil
}

// Every successful acknowledgement must still belong to this exact owned
// executor and authorization. Only the controller calls these methods; the
// driver epoch is advanced serially and cannot name a replacement runtime.
type pairLeaseOwner struct {
	plane     pairLinuxPlane
	epoch     *pairDriverEpoch
	namespace string
	pid       int
}

func (v *linuxPairDriver) beginLease() (pairLeaseOwner, bool) {
	ns, pid, ok := v.plane.identity()
	if !ok || ns != "wfpp-"+v.d.ID || pid <= 0 {
		return pairLeaseOwner{}, false
	}
	v.epoch = new(pairDriverEpoch)
	return pairLeaseOwner{v.plane, v.epoch, ns, pid}, true
}

func (p pairLeaseOwner) sameIdentity() bool {
	ns, pid, ok := p.plane.identity()
	return ok && ns == p.namespace && pid == p.pid
}

func (v *linuxPairDriver) verifyLeaseAck(c context.Context, p pairLeaseOwner) error {
	// current checks the original approval object, including retirement and
	// expiry. Check the captured owner *after* consulting the approval source.
	if v.current(c) && v.epoch == p.epoch && p.sameIdentity() && c.Err() == nil {
		return nil
	}
	// A successful executor response can already have opened the gate. Do
	// not signal success or defer closing to the next controller tick.
	v.epoch = new(pairDriverEpoch)
	v.closed = false
	v.cleaned = false
	v.prepared = false
	v.selected = -1
	if p.sameIdentity() {
		cc, cancel := context.WithTimeout(context.WithoutCancel(c), 4*time.Second)
		err := p.plane.revoke(cc)
		ok := err == nil && cc.Err() == nil && p.sameIdentity()
		cancel()
		if ok {
			v.closed = true
			return errPair
		}
	}
	// Unknown closure: stop only the originally acquired per-owner plane.
	// No lookup of a replacement process, namespace, approval or route.
	v.retired = true
	cc, cancel := context.WithTimeout(context.WithoutCancel(c), 5*time.Second)
	defer cancel()
	p.plane.stop(cc)
	return errPair
}

func (v *linuxPairDriver) GrantUntil(c context.Context, until time.Time) error {
	if !v.closed || v.selected < 0 || !v.current(c) {
		return errPair
	}
	p, ok := v.beginLease()
	if !ok {
		return errPair
	}
	if e := p.plane.grant(c, until); e != nil {
		return e
	}
	if e := v.verifyLeaseAck(c, p); e != nil {
		return e
	}
	v.closed = false
	return nil
}
func (v *linuxPairDriver) RenewUntil(c context.Context, old, until time.Time) error {
	if v.closed || v.selected < 0 || !v.current(c) {
		return errPair
	}
	p, ok := v.beginLease()
	if !ok {
		return errPair
	}
	if e := p.plane.renew(c, old, until); e != nil {
		return e
	}
	return v.verifyLeaseAck(c, p)
}
func (v *linuxPairDriver) canPin(k PairProbeKey, leg int) bool {
	switch k.Direction {
	case "business":
		return leg == v.selected
	case "preflight":
		return v.closed
	case "recovery":
		return !v.closed && leg == 0 && v.selected == 1
	}
	return false
}

func (v *linuxPairDriver) PinPairProbe(c context.Context, k PairProbeKey, t PairProbeTargets) (PairLocalProbePin, error) {
	bad := PairLocalProbePin{}
	leg := pairBindingLeg(v.d, k, t)
	if leg < 0 || !v.prepared || t != v.t || !v.canPin(k, leg) || !v.current(c) {
		return bad, errPair
	}
	ns, pid, ok := v.plane.identity()
	b := PairProbeBinding{v.d, k, t, ns, pid, pairMixedInbound(leg, k.Direction)}
	if !ok || !b.validMixedBinding() {
		return bad, errPair
	}
	epoch := v.epoch
	current := func(ctx context.Context) bool {
		if !v.current(ctx) || v.epoch != epoch || !v.prepared || !v.canPin(k, leg) {
			return false
		}
		n, p, ok := v.plane.identity()
		return ok && n == ns && p == pid && ctx.Err() == nil
	}
	pin, e := v.p.authority.PinPair(c, b)
	if e != nil || pin.Probe == nil || pin.Check == nil || !current(c) {
		return bad, errPair
	}
	ip, ok := public4(v.d.Failover.Expected)
	if !ok {
		return bad, errPair
	}
	pin.Probe = guardedPairProbe{pin.Probe, pairRoundKey(k), strictprobe.FixedTarget{ID: t.ID, Expected: ip}, current}
	check := pin.Check
	pin.Check = func(ctx context.Context, key PairProbeKey) (PairLocalWitness, error) {
		if key != k || !current(ctx) {
			return PairLocalWitness{}, errPair
		}
		w, e := check(ctx, key)
		if e != nil || w.Key != key || !current(ctx) {
			return PairLocalWitness{}, errPair
		}
		return w, nil
	}
	return pin, nil
}

// Native operations apply only to the namespace created for this pair. The
// old kernel process and its conntrack entries are removed while blocked.
// Both business and DoH use one replacement graph, never two mutations.
type nativePairPlane struct {
	b                 *linuxBackend
	d                 model.StrictDevice
	ct                string
	x                 *linuxInstance
	nsFile            *os.File
	device            *pairDevice
	ownedNS           bool
	config, configDir *os.File
}

func (n *nativePairPlane) named() bool {
	if n.x == nil || n.nsFile == nil {
		return false
	}
	a, e := n.nsFile.Stat()
	if e != nil {
		return false
	}
	b, e := os.Stat(filepath.Join("/run/netns", n.x.ns))
	return e == nil && os.SameFile(a, b)
}

// Bind each child command to the held namespace descriptor, not its
// reusable name. Refuse the host namespace even if an unexpected name maps to it.
func (n *nativePairPlane) ownedCommand(ctx context.Context, bin string, args ...string) (*exec.Cmd, error) {
	if !n.named() {
		return nil, errPair
	}
	return n.pinnedCommand(ctx, bin, args...)
}

// Shutdown must still reach the original namespace if its public name
// disappears. No command may enter a replacement namespace by name.
func (n *nativePairPlane) pinnedCommand(ctx context.Context, bin string, args ...string) (*exec.Cmd, error) {
	if !n.ownedNS || n.nsFile == nil || !filepath.IsAbs(bin) {
		return nil, errPair
	}
	held, e := n.nsFile.Stat()
	host, herr := os.Stat("/proc/self/ns/net")
	if e != nil || herr != nil || os.SameFile(held, host) {
		return nil, errPair
	}
	for _, candidate := range []string{"/usr/bin/nsenter", "/bin/nsenter", "/usr/sbin/nsenter", "/sbin/nsenter"} {
		info, e := os.Stat(candidate)
		if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
			continue
		}
		a := append([]string{"--net=/proc/self/fd/3", "--", bin}, args...)
		var cmd *exec.Cmd
		if ctx == nil {
			cmd = exec.Command(candidate, a...)
		} else {
			cmd = exec.CommandContext(ctx, candidate, a...)
		}
		cmd.ExtraFiles = []*os.File{n.nsFile}
		cmd.Stderr = io.Discard
		return cmd, nil
	}
	return nil, errUnsupported
}
func (n *nativePairPlane) ownedRun(ctx context.Context, bin string, args ...string) ([]byte, error) {
	cc, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd, e := n.ownedCommand(cc, bin, args...)
	if e != nil {
		return nil, e
	}
	return cmd.Output()
}
func (n *nativePairPlane) identity() (string, int, bool) {
	if !n.named() || !n.x.Alive() || n.x.proc == nil || n.x.proc.Process == nil {
		return "", 0, false
	}
	pid := n.x.proc.Process.Pid
	a, e := os.Stat(fmt.Sprintf("/proc/%d/ns/net", pid))
	if e != nil {
		return "", 0, false
	}
	b, e := n.nsFile.Stat()
	exe, xerr := os.Stat(fmt.Sprintf("/proc/%d/exe", pid))
	expected, berr := os.Stat(n.b.bin)
	host, herr := os.Stat("/proc/self/ns/net")
	return n.x.ns, pid, e == nil && herr == nil && !os.SameFile(b, host) && os.SameFile(a, b) && xerr == nil && berr == nil && os.SameFile(exe, expected)
}
func (n *nativePairPlane) prepare(c context.Context, g PairTopology) error {
	if n.x != nil || pairDeviceCapability() != nil {
		return errUnsupported
	}
	inst, e := n.b.startSealed(c, n.d, g.KernelJSON, "wfpp-"+n.d.ID, g.NamespaceFirewall)
	if e != nil {
		return e
	}
	x, ok := inst.(*linuxInstance)
	if !ok {
		if inst != nil {
			inst.Close(c)
		}
		return errPair
	}
	n.x = x
	if e = n.pinConfig(); e != nil {
		return e
	}
	n.nsFile, e = os.Open(filepath.Join("/run/netns", x.ns))
	if e != nil {
		return errPair
	}
	e = n.bindDevice(c)
	// bindDevice validates the exact worker, namespace and executable.
	// A failed bind can still be safely cleaned up if the worker proves
	// the namespace identity before we signal it.
	_, _, live := n.identity()
	n.ownedNS = e == nil || live
	return e
}
func (n *nativePairPlane) revoke(c context.Context) error {
	if n.x == nil {
		return c.Err()
	}
	if !n.named() {
		return errPair
	}
	return n.gate().Revoke(c)
}
func (n *nativePairPlane) clean(c context.Context) error {
	if !n.named() || !n.x.Alive() {
		return errPair
	}
	if e := n.revoke(c); e != nil {
		return e
	}
	if e := n.x.proc.Process.Kill(); e != nil {
		return e
	}
	select {
	case <-n.x.done:
	case <-c.Done():
		return c.Err()
	}
	if e := n.releaseDevice(); e != nil {
		return e
	}
	// If another process has the namespace, cleanup cannot be proven.
	if p, e := command(c, "", n.b.ip, "netns", "pids", n.x.ns); e != nil || len(bytes.TrimSpace(p)) != 0 {
		return errPair
	}
	if _, e := n.ownedRun(c, n.ct, "-F"); e != nil {
		return errPair
	}
	for _, f := range []string{"ipv4", "ipv6"} {
		if p, e := n.ownedRun(c, n.ct, "-L", "-f", f); e != nil || len(bytes.TrimSpace(p)) != 0 {
			return errPair
		}
	}
	return nil
}
func (n *nativePairPlane) selectGraph(c context.Context, g PairTopology) error {
	if !n.named() || n.x.Alive() || c.Err() != nil {
		return errPair
	}
	x := n.x
	if !n.configCurrent() {
		return errPair
	}
	if e := writeSecret(x.file, g.KernelJSON, 0600); e != nil {
		return e
	}
	if e := n.pinConfig(); e != nil {
		return e
	}
	dir := filepath.Dir(x.file)
	if _, e := n.ownedRun(c, n.b.bin, "check", "-c", x.file, "-D", dir, "--disable-color"); e != nil {
		return errPair
	}
	p, e := n.ownedCommand(nil, n.b.bin, "run", "-c", x.file, "-D", dir, "--disable-color")
	if e != nil {
		return e
	}
	p.Stdout, p.Stderr = io.Discard, io.Discard
	p.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if e := startObservedPairReplacement(x, p); e != nil {
		return e
	}
	return n.bindDevice(c)
}
func (n *nativePairPlane) grant(c context.Context, u time.Time) error {
	if _, _, ok := n.identity(); !ok {
		return errPair
	}
	return n.gate().GrantUntil(c, u)
}
func (n *nativePairPlane) renew(c context.Context, o, u time.Time) error {
	if _, _, ok := n.identity(); !ok {
		return errPair
	}
	return n.gate().RenewUntil(c, o, u)
}
func pairSameFile(f *os.File, path string) bool {
	if f == nil {
		return false
	}
	got, err := f.Stat()
	want, e := os.Lstat(path)
	return err == nil && e == nil && os.SameFile(got, want)
}

func (n *nativePairPlane) configCurrent() bool {
	return n.x != nil && pairSameFile(n.configDir, filepath.Dir(n.x.file)) && pairSameFile(n.config, n.x.file)
}

func (n *nativePairPlane) pinConfig() error {
	dir := filepath.Dir(n.x.file)
	if n.configDir == nil {
		d, err := os.Open(dir)
		if err != nil {
			return err
		}
		n.configDir = d
	}
	if !pairSameFile(n.configDir, dir) {
		return errPair
	}
	f, e := os.OpenFile(n.x.file, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if e != nil {
		return e
	}
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || !pairSameFile(f, n.x.file) {
		_ = f.Close()
		return errPair
	}
	if n.config != nil {
		_ = n.config.Close()
	}
	n.config = f
	return nil
}

func (n *nativePairPlane) unpinConfig() {
	if n.configCurrent() {
		dir := filepath.Dir(n.x.file)
		// unlinkat targets the held parent even if its name changes.
		if unix.Unlinkat(int(n.configDir.Fd()), filepath.Base(n.x.file), 0) == nil && pairSameFile(n.configDir, dir) {
			_ = unix.Rmdir(dir)
		}
	}
	if n.config != nil {
		_ = n.config.Close()
		n.config = nil
	}
	if n.configDir != nil {
		_ = n.configDir.Close()
		n.configDir = nil
	}
}

// Detach the mount referred to by the original open file, never the
// then-current occupant of a reusable /run/netns name. A fresh live mount
// cannot be unlinked. Preserve anything other than an empty mount stub.
func detachPairMount(held *os.File, name string) {
	if !pairSameFile(held, name) {
		return
	}
	var fs unix.Statfs_t
	if unix.Fstatfs(int(held.Fd()), &fs) != nil || fs.Type != unix.NSFS_MAGIC {
		return
	}
	if unix.Unmount(fmt.Sprintf("/proc/self/fd/%d", held.Fd()), unix.MNT_DETACH) != nil {
		return
	}
	var st unix.Stat_t
	if unix.Lstat(name, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFREG && st.Uid == 0 && st.Size == 0 && st.Nlink == 1 {
		_ = unix.Unlink(name)
	}
}

func (n *nativePairPlane) stop(c context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c), 5*time.Second)
	defer cancel()
	if g := n.gate(); g != nil {
		// Revoke by the immutable device descriptor even after a name swap.
		// If acknowledgement is uncertain, still cut the link and worker.
		_ = g.Revoke(ctx)
	}
	if x := n.x; x != nil {
		if n.ownedNS && n.b != nil {
			down, stop := context.WithTimeout(ctx, 2*time.Second)
			if cmd, e := n.pinnedCommand(down, n.b.ip, "link", "set", "dev", "wfslan", "down"); e == nil {
				_ = cmd.Run()
			}
			stop()
		}
		if x.proc != nil && x.proc.Process != nil && x.Alive() {
			_ = x.proc.Process.Kill()
			select {
			case <-x.done:
			case <-ctx.Done():
			}
		}
		if n.ownedNS && x.ns == "wfpp-"+n.d.ID && idPattern.MatchString(n.d.ID) {
			detachPairMount(n.nsFile, filepath.Join("/run/netns", x.ns))
		}
	}
	_ = n.releaseDevice()
	n.ownedNS = false
	n.unpinConfig()
	if n.nsFile != nil {
		_ = n.nsFile.Close()
		n.nsFile = nil
	}
	n.x = nil
}

var _ PairLocalOwnerProvider = (*linuxPairProvider)(nil)
var _ PairLocalOwner = (*linuxPairDriver)(nil)
