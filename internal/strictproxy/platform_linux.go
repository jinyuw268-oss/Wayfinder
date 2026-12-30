package strictproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

type linuxBackend struct {
	ip, nft, sysctl, bin, self, run string
}

func platformBackend(paths ports.Paths) backend {
	if os.Getenv("WAYFINDER_STRICT_GUARD") != "1" || os.Geteuid() != 0 {
		return unsupportedBackend{}
	}
	ip, e1 := exec.LookPath("ip")
	nft, e2 := exec.LookPath("nft")
	sysctl, e3 := exec.LookPath("sysctl")
	self, e4 := os.Executable()
	bin, e5 := filepath.Abs(paths.KernelBin)
	run, e6 := filepath.Abs(filepath.Join(paths.RunDir, "strict-proxy"))
	if errors.Join(e1, e2, e3, e4, e5, e6) != nil {
		return unsupportedBackend{}
	}
	return &linuxBackend{ip: ip, nft: nft, sysctl: sysctl, bin: bin, self: self, run: run}
}

func (*linuxBackend) Supported() bool { return true }

func command(ctx context.Context, input, path string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, path, args...)
	if input != "" {
		c.Stdin = strings.NewReader(input)
	}
	// stderr can contain user configuration; never return it to API or logs.
	c.Stderr = io.Discard
	return c.Output()
}

func (b *linuxBackend) InstallGuard(ctx context.Context, raw []byte) error {
	if _, err := command(ctx, string(raw), b.nft, "-f", "-"); err != nil {
		return errors.New("写入 OpenWrt 独立防火墙失败；请检查 nftables 支持和权限")
	}
	return nil
}

func (b *linuxBackend) GuardPresent(ctx context.Context, entries []identity) bool {
	out, err := command(ctx, "", b.nft, "-s", "-nn", "list", "chain", "inet", guardTable, guardChain)
	if err != nil || !bytes.Contains(out, []byte("hook prerouting priority")) {
		return false
	}
	for _, r := range entries {
		if !bytes.Contains(out, []byte("ip saddr "+r.IP+" counter drop")) ||
			!bytes.Contains(out, []byte("ether saddr "+r.MAC+" counter drop")) {
			return false
		}
	}
	return true
}

func checkBridge(d model.StrictDevice) error {
	bridge, err := net.InterfaceByName(d.Interface)
	if err != nil || bridge.Flags&net.FlagUp == 0 {
		return errors.New("局域网接口不存在或未启用")
	}
	p, _ := netip.ParsePrefix(d.GatewayCIDR)
	all, err := net.Interfaces()
	if err != nil {
		return errors.New("无法核对 OpenWrt 本机地址")
	}
	same := false
	for _, inf := range all {
		addrs, err := inf.Addrs()
		if err != nil {
			return errors.New("无法读取 OpenWrt 本机地址")
		}
		for _, a := range addrs {
			network, err := netip.ParsePrefix(a.String())
			if err != nil || !network.Addr().Is4() {
				continue
			}
			if network.Addr() == p.Addr() {
				return errors.New("专用网关与 OpenWrt 本机地址冲突")
			}
			if inf.Index == bridge.Index && network.Masked() == p.Masked() {
				same = true
			}
		}
	}
	if !same {
		return errors.New("专用网关前缀必须与选中的 OpenWrt 局域网接口一致")
	}
	return nil
}

type linuxInstance struct {
	atomicPlane   *nativePairPlane
	atomicUntil   time.Time
	atomicRetired bool
	atomicConfig  os.FileInfo
	// Immutable optional read side of this exact held child. The .8 kernel
	// may provide a live snapshot; missing evidence is never synthesized.
	appliedDomain linuxAppliedDomainReader
	terminalDNS   *terminalObserver
	fixed         *linuxRoundAuthority
	driver        *linuxBackend
	device        model.StrictDevice
	ns, file      string
	proc          *exec.Cmd
	done          <-chan struct{}
}

func (x *linuxInstance) run(ctx context.Context, input, path string, args ...string) ([]byte, error) {
	full := []string{"netns", "exec", x.ns, path}
	return command(ctx, input, x.driver.ip, append(full, args...)...)
}

func activeFixedAuthority(ctx context.Context, d model.StrictDevice) *linuxRoundAuthority {
	source, _ := ports.Use[LocalRoundAuthority](ctx)
	root, _ := source.(*linuxRoundAuthority)
	return root.forDevice(d.ID, string(d.Exit.Kind)+":"+d.Exit.ID)
}

func (b *linuxBackend) Start(ctx context.Context, d model.StrictDevice, cfg kernelConfig) (instance, error) {
	rules, err := instanceRules(d, cfg.first, cfg.port)
	if err != nil {
		return nil, err
	}
	auth := activeFixedAuthority(ctx, d)
	if auth != nil {
		if auth.p.UseAtomicLease {
			if pairDeviceCapability() != nil || !cfg.first.Is4() || cfg.port == 0 {
				return nil, errPairKernelUnsupported
			}
			// Only the lease hooks change. Keep exactly this single first hop.
			rules, err = instanceFirewall(d, fmt.Sprintf("  ip daddr %s meta l4proto { tcp, udp } th dport %d counter accept\n", cfg.first, cfg.port), true)
			if err != nil {
				return nil, err
			}
		}
		cfg.json, err = auth.compile(cfg.json)
		if err != nil {
			return nil, err
		}
	}
	inst, err := b.startSealed(ctx, d, cfg.json, "wfsp-"+d.ID, rules, cfg.domainInstall)
	if err != nil {
		return nil, err
	}
	x := inst.(*linuxInstance)
	x.fixed = auth
	if auth != nil && auth.p.UseAtomicLease {
		if err = x.bindAtomicLease(ctx); err != nil {
			c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			x.Close(c)
			return nil, err
		}
	}
	return inst, nil
}
func (b *linuxBackend) startSealed(ctx context.Context, d model.StrictDevice, raw []byte, ns, rules string, install ...*domainLaunchExpectation) (instance, error) {
	if (ns != "wfsp-"+d.ID && ns != "wfpp-"+d.ID) || !idPattern.MatchString(d.ID) {
		return nil, errors.New("独立实例标识无效")
	}
	if err := checkBridge(d); err != nil {
		return nil, err
	}
	dir := filepath.Join(b.run, d.ID)
	pair := ns == "wfpp-"+d.ID
	if pair {
		dir = filepath.Join(b.run, "pair", d.ID)
	}
	x := &linuxInstance{driver: b, device: d, ns: ns, file: filepath.Join(dir, "config.json")}
	// Choose the fixed observer before Start, when we can still hand the
	// child a private descriptor. A regular settings change cannot opt in.
	if !pair {
		x.fixed = activeFixedAuthority(ctx, d)
	}
	cleanup := true
	created := false
	if pair {
		removeOwned, err := preparePairConfig(dir, raw, writeSecretOwned)
		if err != nil {
			return nil, errors.New("无法保存专用实例配置")
		}
		defer func() {
			if cleanup {
				if created {
					x.closeNetwork(context.Background())
				}
				removeOwned()
			}
		}()
	} else {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, errors.New("无法创建独立内核运行目录")
		}
		var err error
		if x.fixed != nil && x.fixed.p.UseAtomicLease {
			x.atomicConfig, err = writeSecretOwned(x.file, raw, 0600, true)
			if err != nil {
				x.removeConfig()
			}
		} else {
			err = writeSecret(x.file, raw, 0600)
		}
		if err != nil {
			return nil, errors.New("无法保存独立内核配置")
		}
		defer func() {
			if cleanup {
				if created {
					x.Close(context.Background())
				} else {
					x.removeConfig()
				}
			}
		}()
	}
	// The name is derived from an ID allocated by this module. On a panel
	// restart remove a stale handle only when no process is using it.
	if !pair {
		pids, err := command(ctx, "", b.ip, "netns", "pids", ns)
		if err == nil && strings.TrimSpace(string(pids)) != "" {
			return nil, errors.New("独立实例的旧内核还在退出，请稍后重试")
		}
		_, _ = command(ctx, "", b.ip, "netns", "delete", ns)
	}
	if _, err := command(ctx, "", b.ip, "netns", "add", ns); err != nil {
		return nil, errors.New("无法创建独立网络命名空间；请检查 ip-full 和内核支持")
	}
	created = true
	for _, kv := range []string{"net.ipv4.ip_forward=0", "net.ipv4.conf.all.rp_filter=0", "net.ipv4.conf.default.rp_filter=0"} {
		if _, err := x.run(ctx, "", b.sysctl, "-qw", kv); err != nil {
			return nil, errors.New("无法设置命名空间的禁止路由转发选项")
		}
	}
	// Linux images without IPv6 do not expose these sysctls; nft still drops IPv6 inputs/outputs.
	_, _ = x.run(ctx, "", b.sysctl, "-qw", "net.ipv6.conf.all.disable_ipv6=1", "net.ipv6.conf.default.disable_ipv6=1")
	if _, err := x.run(ctx, rules, b.nft, "-f", "-"); err != nil {
		return nil, errors.New("无法载入独立 nftables 规则；请检查 kmod-nft-tproxy")
	}
	// Keep the dedicated gateway down until the namespace is sealed.
	setup := [][]string{
		{"link", "add", "link", d.Interface, "name", "wfslan", "address", gatewayMAC(d.ID), "netns", ns, "type", "macvlan", "mode", "bridge"},
		{"-n", ns, "link", "set", "lo", "up"},
		{"-n", ns, "addr", "add", d.GatewayCIDR, "dev", "wfslan"},
		{"-n", ns, "-4", "route", "add", "local", "default", "dev", "lo", "table", "100"},
		{"-n", ns, "-4", "rule", "add", "pref", "100", "fwmark", "1", "lookup", "100"},
		{"-n", ns, "link", "set", "wfslan", "up"},
		{"-n", ns, "-4", "route", "add", "default", "via", d.Upstream, "dev", "wfslan"},
	}
	for i, args := range setup {
		if _, err := command(ctx, "", b.ip, args...); err != nil {
			return nil, fmt.Errorf("无法配置独立网关（步骤 %d）；请核对网桥、macvlan 和策略路由支持", i+1)
		}
	}
	if _, err := x.run(ctx, "", b.bin, "check", "-c", x.file, "-D", dir, "--disable-color"); err != nil {
		return nil, errors.New("独立内核拒绝配置；设备保持阻断")
	}
	// This process deliberately does not use Manager.launchWithFallback.
	x.proc = exec.Command(b.ip, "netns", "exec", ns, b.bin, "run", "-c", x.file, "-D", dir, "--disable-color")
	x.proc.Stdout, x.proc.Stderr = io.Discard, io.Discard
	x.proc.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	var expectation *domainLaunchExpectation
	if len(install) == 1 {
		expectation = install[0]
	}
	if _, err := startLinuxDomainProcess(ctx, x, x.proc, raw, expectation, pair); err != nil {
		if errors.Is(err, errDomainOwner) {
			return nil, errDomainOwner
		}
		return nil, errors.New("启动独立内核失败；设备保持阻断")
	}
	cleanup = false
	return x, nil
}

func (x *linuxInstance) Alive() bool {
	if x.done == nil {
		return false
	}
	select {
	case <-x.done:
		return false
	default:
		return true
	}
}

func (x *linuxInstance) Lease(ctx context.Context, open bool) error {
	if x.atomicPlane != nil {
		// Opening the optional kernel gate requires the manager's exact old
		// cutoff. Other call sites (including trials) cannot refresh it.
		if open {
			return errPairKernelRejected
		}
		return x.revokeAtomicLease(ctx)
	}
	if x.atomicRetired {
		return errPairKernelOwner
	}
	input, err := leaseRules(x.device.IP, open)
	if err != nil {
		return err
	}
	if _, err = x.run(ctx, input, x.driver.nft, "-f", "-"); err != nil {
		return errors.New("无法更新独立防火墙放行；停止该实例")
	}
	return nil
}

func (x *linuxInstance) Check(ctx context.Context, reportIP bool) (string, error) {
	mode := "check"
	if reportIP {
		mode = "exit-ip"
	}
	out, err := x.run(ctx, "", x.driver.self, "strict-proxy-local", mode)
	if err != nil {
		return "", errors.New("指定出口或防泄漏 DNS 健康检查未通过")
	}
	return strings.TrimSpace(string(out)), nil
}

func (x *linuxInstance) Online(ctx context.Context) bool {
	out, err := command(ctx, "", x.driver.ip, "-j", "-n", x.ns, "-4", "neigh", "show", "to", x.device.IP, "dev", "wfslan")
	var neighbors []struct {
		MAC   string   `json:"lladdr"`
		State []string `json:"state"`
	}
	if err != nil || json.Unmarshal(out, &neighbors) != nil {
		return false
	}
	return slices.ContainsFunc(neighbors, func(n struct {
		MAC   string   `json:"lladdr"`
		State []string `json:"state"`
	}) bool {
		return strings.EqualFold(n.MAC, x.device.MAC) && slices.Contains(n.State, "REACHABLE")
	})
}

func (x *linuxInstance) Connections(ctx context.Context) ([]model.StrictDeviceConnection, error) {
	out, err := x.run(ctx, "", x.driver.self, "strict-proxy-local", "connections")
	var records []model.StrictDeviceConnection
	if err != nil || json.Unmarshal(out, &records) != nil {
		return nil, errors.New("该设备的独立连接表暂不可用")
	}
	return records, nil
}

func (x *linuxInstance) ownsAtomicNamespace() bool {
	p := x.atomicPlane
	if p == nil || p.x != x || p.b != x.driver || p.d != x.device || !idPattern.MatchString(x.device.ID) ||
		x.ns != "wfsp-"+x.device.ID || !pairSameFile(p.nsFile, filepath.Join("/run/netns", x.ns)) {
		return false
	}
	held, err := p.nsFile.Stat()
	host, hostErr := os.Stat("/proc/self/ns/net")
	return err == nil && hostErr == nil && !os.SameFile(held, host)
}

func (x *linuxInstance) closeNetwork(ctx context.Context) {
	p := x.atomicPlane
	if p != nil {
		defer x.releaseAtomicLease()
	}
	down := x.Lease(ctx, false) != nil
	if p != nil {
		// The manager serializes shutdown and replacement. Lower the owned
		// macvlan even after revocation: namespace teardown can retain its MAC.
		down = x.ownsAtomicNamespace()
	}
	if down {
		_, _ = command(ctx, "", x.driver.ip, "-n", x.ns, "link", "set", "wfslan", "down")
	}
	if x.Alive() {
		_ = x.proc.Process.Kill()
		select {
		case <-x.done:
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	if p == nil {
		_, _ = command(ctx, "", x.driver.ip, "netns", "delete", x.ns)
	} else if x.ownsAtomicNamespace() {
		detachPairMount(p.nsFile, filepath.Join("/run/netns", x.ns))
	}
}

func (x *linuxInstance) Close(ctx context.Context) {
	// A late cleanup must never follow the device's reused paths.
	if x.atomicRetired && x.atomicPlane == nil {
		return
	}
	x.closeNetwork(ctx)
	x.removeConfig()
}

func (x *linuxInstance) removeConfig() {
	if x.atomicRetired || x.fixed != nil && x.fixed.p.UseAtomicLease {
		st, err := os.Lstat(x.file)
		if x.atomicConfig == nil || err != nil || !os.SameFile(x.atomicConfig, st) {
			return
		}
	}
	_ = os.Remove(x.file)
	if strings.HasPrefix(x.ns, "wfpp-") {
		_ = os.Remove(filepath.Dir(x.file))
	}
}
