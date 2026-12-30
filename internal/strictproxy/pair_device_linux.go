package strictproxy

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Fixed-width ABI shared with packaging/pair-gate/wayfinder_pair.c.
// A new descriptor starts unbound. Its only allowed binding is immutable.
// Closing this descriptor unregisters the hooks and never authorizes traffic.
const (
	pairABI   = 0x57465001
	pairIoctl = 0xc0585736
)

const (
	pairInfo = iota
	pairBind
	pairGrant
	pairRenew
	pairRevoke
)

type pairMessage struct {
	ABI, Op, Caps, PID, NSFD, Addr                             uint32
	Dev, Ino, Birth, Generation, Old, Until, Committed, Cutoff uint64
}

type pairDevice struct {
	file  *os.File
	scope pairKernelScope
}

func (d *pairDevice) capabilities() pairKernelCapabilities {
	if d == nil || d.file == nil || !d.scope.valid() {
		return 0
	}
	return pairKernelRequired
}

func (d *pairDevice) exchange(m pairMessage) (pairMessage, error) {
	if d == nil || d.file == nil || unsafe.Sizeof(m) != 88 {
		return pairMessage{}, errPairKernelOwner
	}
	m.ABI = pairABI
	reply := m
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, d.file.Fd(), pairIoctl, uintptr(unsafe.Pointer(&reply)))
	runtime.KeepAlive(d.file)
	if errno != 0 {
		switch errno {
		case unix.ESTALE:
			return pairMessage{}, errPairKernelStale
		case unix.ERANGE, unix.EINVAL:
			return pairMessage{}, errPairKernelRejected
		}
		return pairMessage{}, errors.Join(errPairKernelUncertain, errno)
	}
	m.Caps = uint32(pairKernelRequired)
	switch m.Op {
	case pairBind:
		m.Birth, m.Generation = reply.Birth, reply.Generation
	case pairGrant, pairRenew, pairRevoke:
		m.Committed, m.Cutoff = reply.Committed, m.Until
		if m.Committed == 0 || int64(m.Committed) < 0 {
			return pairMessage{}, errPairKernelUncertain
		}
	}
	if m != reply {
		return pairMessage{}, errPairKernelUncertain
	}
	return reply, nil
}

func openPairDevice() (*pairDevice, error) {
	fd, err := unix.Open("/dev/wayfinder-pair", unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.Join(errPairKernelUnsupported, err)
	}
	d := &pairDevice{file: os.NewFile(uintptr(fd), "wayfinder-pair")}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFCHR || st.Mode&0077 != 0 || st.Uid != 0 || unix.Major(uint64(st.Rdev)) != 10 {
		d.file.Close()
		return nil, errPairKernelOwner
	}
	if _, err = d.exchange(pairMessage{Op: pairInfo}); err != nil {
		d.file.Close()
		return nil, errors.Join(errPairKernelUnsupported, err)
	}
	return d, nil
}

// Only this explicit provider probes the optional device. The stock nft
// writer continues to report exactly one capability, including on this host.
func pairDeviceCapability() error {
	d, err := openPairDevice()
	if err != nil {
		return err
	}
	return d.file.Close()
}

func bindPairDevice(ns *os.File, pid int, ip string) (*pairDevice, error) {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is4() || addr.IsUnspecified() || ns == nil || pid <= 0 {
		return nil, errPairKernelOwner
	}
	var st unix.Stat_t
	if unix.Fstat(int(ns.Fd()), &st) != nil {
		return nil, errPairKernelOwner
	}
	v := addr.As4()
	m := pairMessage{Op: pairBind, PID: uint32(pid), NSFD: uint32(ns.Fd()), Dev: uint64(st.Dev), Ino: st.Ino, Addr: binary.NativeEndian.Uint32(v[:])}
	d, err := openPairDevice()
	if err != nil {
		return nil, err
	}
	reply, err := d.exchange(m)
	runtime.KeepAlive(ns)
	d.scope = pairKernelScope{m.Dev, m.Ino, reply.Birth, reply.Generation}
	if err != nil || !d.scope.valid() {
		d.file.Close()
		return nil, errors.Join(errPairKernelOwner, err)
	}
	return d, nil
}

func (d *pairDevice) message(scope pairKernelScope) (pairMessage, error) {
	if d == nil || d.scope != scope || !scope.valid() {
		return pairMessage{}, errPairKernelStale
	}
	return pairMessage{Dev: scope.namespaceDev, Ino: scope.namespaceInode, Birth: scope.processBirth, Generation: scope.generation}, nil
}

func (d *pairDevice) apply(ctx context.Context, q pairKernelRequest) (pairKernelReceipt, error) {
	var empty pairKernelReceipt
	m, err := d.message(q.scope)
	if err != nil {
		return empty, err
	}
	if ctx.Err() != nil || q.until.UnixNano() <= 0 || !time.Unix(0, q.until.UnixNano()).Equal(q.until) {
		return empty, errPairKernelRejected
	}
	m.Until = uint64(q.until.UnixNano())
	switch q.operation {
	case kernelGrant:
		if !q.old.IsZero() {
			return empty, errPairKernelRejected
		}
		m.Op = pairGrant
	case kernelRenew:
		if !pairKernelRenewShape(q.old, q.until) || q.old.UnixNano() <= 0 || !time.Unix(0, q.old.UnixNano()).Equal(q.old) {
			return empty, errPairKernelStale
		}
		m.Op = pairRenew
		m.Old = uint64(q.old.UnixNano())
	default:
		return empty, errPairKernelRejected
	}
	resp, err := d.exchange(m)
	if err != nil {
		return empty, err
	}
	return pairKernelReceipt{request: q, committedAt: time.Unix(0, int64(resp.Committed)).UTC(), cutoff: time.Unix(0, int64(resp.Cutoff)).UTC()}, nil
}

func (d *pairDevice) close(ctx context.Context, s pairKernelScope) error {
	m, err := d.message(s)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	m.Op = pairRevoke
	_, err = d.exchange(m)
	return err
}

func (n *nativePairPlane) releaseDevice() error {
	if n.device == nil {
		return nil
	}
	d := n.device
	n.device = nil
	return d.file.Close()
}

func (n *nativePairPlane) gate() *linuxPairKernelGate {
	if n.device == nil {
		return nil
	}
	return &linuxPairKernelGate{execute: n.device, scope: n.device.scope}
}

// exec.Start returns before the namespace helper has necessarily executed
// the selected binary. Never attach to that helper or grant it a lease.
func (n *nativePairPlane) bindDevice(ctx context.Context) error {
	if n.device != nil {
		return errPairKernelOwner
	}
	wait, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for n.x != nil && n.x.Alive() && wait.Err() == nil {
		if _, pid, ok := n.identity(); ok {
			d, err := bindPairDevice(n.nsFile, pid, n.d.IP)
			if err != nil {
				return fmt.Errorf("pair gate bind: %w", err)
			}
			n.device = d
			if _, now, valid := n.identity(); !valid || now != pid || wait.Err() != nil {
				_ = n.releaseDevice()
				return errPairKernelOwner
			}
			return n.gate().Capability()
		}
		select {
		case <-wait.Done():
			return wait.Err()
		case <-tick.C:
		}
	}
	return errPairKernelOwner
}
