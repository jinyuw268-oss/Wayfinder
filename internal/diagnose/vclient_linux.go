//go:build linux

package diagnose

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"wayfinder/internal/model"
)

// linuxVC 用 ip 命令建网络命名空间与 veth,经 nsRunner 在命名空间里做 DHCP、DNS 查询与访问。
// 命名、网桥所在命名空间、候选网桥、改指地址与 DNS 端口都是字段,集成测试替换成自己的。
type linuxVC struct {
	// bridgeNS LAN 网桥所在的命名空间;生产环境为空(默认命名空间),集成测试里是测试的 LAN 命名空间。
	bridgeNS string
	// lanDevices 候选 LAN 网卡名,按序取第一个是网桥的。
	lanDevices func(context.Context) []string
	// clientNS / hostIf / clientIf 模拟终端的命名空间与 veth 两端名。
	clientNS string
	hostIf   string
	clientIf string
	// repointAddr 改指目标(本机 LAN 地址);零值时取本机在终端网段里的地址。集成测试里显式给出。
	repointAddr netip.Addr
	// dnsPort 终端查询 DNS 用的端口(生产 53;集成测试用段内端口)。
	dnsPort int
	// dhcpTimeout 一轮 DHCP 的时限。
	dhcpTimeout time.Duration
}

// newVCBackend 生产默认:LAN 网桥按 ubus 与 br-lan 找,命名用 wf-vc 前缀,DNS 端口 53。
func newVCBackend() vcBackend {
	return &linuxVC{
		lanDevices:  ubusLANDevices,
		clientNS:    "wf-vc",
		hostIf:      "wf-vc-h",
		clientIf:    "wf-vc-c",
		dnsPort:     53,
		dhcpTimeout: 6 * time.Second,
	}
}

// cleanupStack 按建立的逆序撤销已经做过的系统操作。
type cleanupStack []func()

func (s *cleanupStack) push(f func()) { *s = append(*s, f) }

func (s *cleanupStack) run() {
	for i := len(*s) - 1; i >= 0; i-- {
		(*s)[i]()
	}
	*s = nil
}

// run 建拓扑、经 DHCP 入网、必要时改指本机。任何一步失败都按逆序撤销已做的操作(发过 REQUEST 就先发 RELEASE)。
func (b *linuxVC) run(ctx context.Context, p vcParams) (_ *vcSession, err error) {
	if _, err := exec.LookPath("ip"); err != nil {
		return nil, notSupportedVC("模拟局域网终端需要 ip 命令（OpenWrt 上装 ip-full）")
	}
	bridge, err := b.findBridge(ctx)
	if err != nil {
		return nil, err
	}
	// 清掉上次异常退出留下的同名网卡与命名空间;不存在时命令失败,忽略。
	_ = b.ipCleanup(b.bridgeNS, "link", "del", b.hostIf)
	_ = b.ipCleanup("", "netns", "del", b.clientNS)

	var undo cleanupStack
	defer func() {
		if err != nil {
			undo.run()
		}
	}()
	if _, err := b.ip(ctx, "", "netns", "add", b.clientNS); err != nil {
		return nil, notSupportedVC("建网络命名空间失败（OpenWrt 上需要 ip-full）：%s", err.Error())
	}
	undo.push(func() { b.cleanupLogged("", "netns", "del", b.clientNS) })
	// veth 在网桥所在的命名空间里建,对端直接落进终端命名空间,不经过别的命名空间。
	if _, err := b.ip(ctx, b.bridgeNS, "link", "add", b.hostIf, "type", "veth", "peer", "name", b.clientIf, "netns", b.clientNS); err != nil {
		return nil, notSupportedVC("建 veth 失败（OpenWrt 上需要 kmod-veth）：%s", err.Error())
	}
	undo.push(func() { b.cleanupLogged(b.bridgeNS, "link", "del", b.hostIf) })
	for _, args := range [][]string{{"link", "set", b.hostIf, "master", bridge}, {"link", "set", b.hostIf, "up"}} {
		if _, err := b.ip(ctx, b.bridgeNS, args...); err != nil {
			return nil, vcError("把 veth 接到 LAN 网桥 "+bridge, err)
		}
	}

	runner, err := enterNetns(b.clientNS)
	if err != nil {
		return nil, vcError("进入网络命名空间", err)
	}
	undo.push(runner.stop)
	var sysErr error
	if err := runner.do(func() { sysErr = prepareClientNetns(b.clientIf) }); err != nil {
		return nil, err
	}
	if sysErr != nil {
		return nil, vcError("调整命名空间的内核参数", sysErr)
	}
	mac, err := randomLocalMAC(rand.Read)
	if err != nil {
		return nil, vcError("生成 MAC", err)
	}
	for _, args := range [][]string{
		{"link", "set", b.clientIf, "address", mac.String()},
		{"link", "set", b.clientIf, "up"},
		{"link", "set", "lo", "up"},
	} {
		if _, err := b.ip(ctx, b.clientNS, args...); err != nil {
			return nil, vcError("配置终端网卡", err)
		}
	}

	client := dhcpClient{ifName: b.clientIf, mac: mac, xid: randomXID()}
	deadline := time.Now().Add(b.dhcpTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	var (
		lease   clientLease
		dhcpErr error
		// addrSet 终端网卡上已经配好租约地址;清理时据此决定 RELEASE 单播还是广播。
		addrSet bool
	)
	if err := runner.do(func() {
		lease, dhcpErr = client.exchange(deadline, func(offered clientLease) {
			// 发出 REQUEST 之后服务器可能已经记下租约(ACK 可能丢了):从这里起无论成败都要 RELEASE。
			undo.push(func() { b.release(runner, client, offered, addrSet) })
		})
	}); err != nil {
		return nil, err
	}
	if dhcpErr != nil {
		return nil, dhcpErr
	}
	if !lease.ip.Is4() || lease.ip.IsUnspecified() {
		return nil, model.NewError(model.CodeUnavailable, "模拟终端 DHCP 入网失败：ACK 里没有 IPv4 地址")
	}
	subnet := netip.PrefixFrom(lease.ip, lease.mask)
	if _, err := b.ip(ctx, b.clientNS, "addr", "add", subnet.String(), "dev", b.clientIf); err != nil {
		return nil, vcError("给终端配地址", err)
	}
	addrSet = true

	vc := model.VirtualClient{
		Name:    b.clientIf,
		MAC:     mac.String(),
		IP:      lease.ip.String(),
		Gateway: addrString(lease.router),
		DNS:     addrString(lease.dns),
	}
	gateway, dns := lease.router, lease.dns
	var sessNotes []model.TraceNote
	boxAddrs := p.localAddrs
	if b.repointAddr.IsValid() {
		boxAddrs = append([]netip.Addr{b.repointAddr}, boxAddrs...)
	}
	// 旁路由:DHCP 给的网关不是本机(或没给网关)→ 把默认路由与 DNS 改指本机。
	if !gateway.IsValid() || !slices.Contains(boxAddrs, gateway) {
		target := b.repointAddr
		if !target.IsValid() {
			var ok bool
			if target, ok = pickLANAddr(p.localAddrs, lease.ip, lease.mask); !ok {
				return nil, notSupportedVC("本机在虚拟终端所在网段 %s 里没有地址，无法把它的网关与 DNS 改指本机", subnet.Masked())
			}
		}
		sessNotes = append(sessNotes, model.TraceNote{Code: model.NoteGatewayRepointed, Params: map[string]string{
			"dhcpGateway": addrString(lease.router),
			"dhcpDns":     addrString(lease.dns),
			"repointedTo": target.String(),
		}})
		gateway, dns = target, target
		vc.Repointed, vc.Gateway, vc.DNS = true, target.String(), target.String()
	}
	if _, err := b.ip(ctx, b.clientNS, "route", "replace", "default", "via", gateway.String(), "dev", b.clientIf); err != nil {
		return nil, vcError("配置终端的默认路由", err)
	}
	dnsServer := ""
	if dns.IsValid() {
		dnsServer = net.JoinHostPort(dns.String(), strconv.Itoa(b.dnsPort))
	}
	return &vcSession{client: vc, dnsServer: dnsServer, dial: runner.dial, notes: sessNotes, cleanup: undo.run}, nil
}

// release 在终端命名空间里发 DHCP RELEASE(尽力而为,失败只记日志);addrSet 见 dhcpClient.release。
func (b *linuxVC) release(runner *nsRunner, client dhcpClient, l clientLease, addrSet bool) {
	var err error
	if rerr := runner.do(func() { err = client.release(l, addrSet) }); rerr != nil {
		err = rerr
	}
	if err != nil {
		slog.Warn("模拟终端发 DHCP RELEASE 失败", "ip", l.ip.String(), "error", err.Error())
	}
}

// findBridge 按候选 LAN 网卡找第一个是网桥的(只认 ip -o link show type bridge 列出的)。
func (b *linuxVC) findBridge(ctx context.Context) (string, error) {
	out, err := b.ip(ctx, b.bridgeNS, "-o", "link", "show", "type", "bridge")
	if err != nil {
		return "", notSupportedVC("列不出网桥（OpenWrt 上需要 ip-full）：%s", err.Error())
	}
	bridges := bridgeNames(out)
	candidates := b.lanDevices(ctx)
	for _, name := range candidates {
		if slices.Contains(bridges, name) {
			return name, nil
		}
	}
	return "", notSupportedVC("找不到 LAN 网桥：候选 %s 都不是网桥（系统里的网桥：%s）",
		strings.Join(candidates, "、"), strings.Join(bridges, "、"))
}

// bridgeNames 读出 `ip -o link show type bridge` 列出的网卡名(每行「序号: 名字: <标志> …」)。
func bridgeNames(out string) []string {
	var names []string
	for _, line := range strings.Split(out, "\n") {
		parts := strings.SplitN(line, ": ", 3)
		if len(parts) < 3 {
			continue
		}
		name, _, _ := strings.Cut(parts[1], "@")
		names = append(names, name)
	}
	return names
}

// ubusLANDevices OpenWrt 上 LAN 接口的网卡(ubus 给的 l3_device 与 device),最后加上默认的 br-lan;
// 没有 ubus(非 OpenWrt)时只有 br-lan。
func ubusLANDevices(ctx context.Context) []string {
	var names []string
	if out, err := exec.CommandContext(ctx, "ubus", "call", "network.interface.lan", "status").Output(); err == nil {
		var st struct {
			L3Device string `json:"l3_device"`
			Device   string `json:"device"`
		}
		if json.Unmarshal(out, &st) == nil {
			names = append(names, st.L3Device, st.Device)
		}
	}
	names = append(names, "br-lan")
	return slices.Compact(slices.DeleteFunc(names, func(s string) bool { return s == "" }))
}

// ip 执行 ip 命令:ns 不为空时加 -n <ns>;失败时错误里带命令的错误输出。
func (b *linuxVC) ip(ctx context.Context, ns string, args ...string) (string, error) {
	if ns != "" {
		args = append([]string{"-n", ns}, args...)
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "ip", args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("ip %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.String(), nil
}

// ipCleanup 清理用的 ip 命令:不受诊断时限约束(诊断超时后也要删净),单条最多 10s。
func (b *linuxVC) ipCleanup(ns string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := b.ip(ctx, ns, args...)
	return err
}

func (b *linuxVC) cleanupLogged(ns string, args ...string) {
	if err := b.ipCleanup(ns, args...); err != nil {
		slog.Warn("模拟终端清理失败", "error", err.Error())
	}
}

// vcError 模拟终端的系统操作失败:内部错误,原因写进 message。
func vcError(step string, err error) *model.Error {
	var me *model.Error
	if errors.As(err, &me) {
		return me
	}
	return model.Errorf(model.CodeInternal, "模拟终端%s失败：%s", step, err.Error())
}

// prepareClientNetns 调整调用线程所在的(终端)命名空间的内核参数,在终端网卡启用前调用;只影响这个临时命名空间:
//   - 关掉 IPv6:主路由的 RA 会给终端一条绕过本机的 IPv6 默认路由,而改指只覆盖 IPv4;内核没有 IPv6 时跳过;
//   - 关掉反向路径过滤:终端拿到地址之前没有任何路由,DHCP 服务器的应答会被当成来源不可达而丢掉
//     (常见 DHCP 客户端用原始套接字收包,不经过这项检查;这里用的是 UDP 套接字)。
func prepareClientNetns(ifName string) error {
	for _, scope := range []string{"all", "default", ifName} {
		err := os.WriteFile("/proc/sys/net/ipv6/conf/"+scope+"/disable_ipv6", []byte("1"), 0o644)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	for _, scope := range []string{"all", ifName} {
		if err := os.WriteFile("/proc/sys/net/ipv4/conf/"+scope+"/rp_filter", []byte("0"), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func randomXID() uint32 {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return binary.BigEndian.Uint32(b[:])
}

// openNetns 打开命名空间文件(/run/netns 或 /var/run/netns)。
func openNetns(name string) (int, error) {
	var lastErr error
	for _, dir := range []string{"/run/netns/", "/var/run/netns/"} {
		fd, err := unix.Open(dir+name, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err == nil {
			return fd, nil
		}
		lastErr = err
	}
	return -1, fmt.Errorf("打不开网络命名空间 %s:%w", name, lastErr)
}

// errRunnerStopped 模拟终端清理之后还想在它的命名空间里做事(如访问结束后才完成的拨号)。
var errRunnerStopped = model.NewError(model.CodeUnavailable, "模拟终端已经清理，不能再在它的命名空间里操作")

// nsRunner 把工作交给一条固定进了目标网络命名空间的 OS 线程执行。
// 这条线程锁定后不再解锁:goroutine 结束时运行时随之销毁线程,切过命名空间的线程不会回到调度器里。
type nsRunner struct {
	fd     int
	reqs   chan func()
	done   chan struct{}
	exited chan struct{}
}

// enterNetns 打开命名空间 name 并起一条进了它的线程。
func enterNetns(name string) (*nsRunner, error) {
	fd, err := openNetns(name)
	if err != nil {
		return nil, err
	}
	r := &nsRunner{fd: fd, reqs: make(chan func()), done: make(chan struct{}), exited: make(chan struct{})}
	errc := make(chan error, 1)
	go func() {
		defer close(r.exited)
		runtime.LockOSThread()
		if err := unix.Setns(fd, unix.CLONE_NEWNET); err != nil {
			errc <- err
			return
		}
		errc <- nil
		for {
			select {
			case fn := <-r.reqs:
				fn()
			case <-r.done:
				return
			}
		}
	}()
	if err := <-errc; err != nil {
		<-r.exited
		_ = unix.Close(fd)
		return nil, err
	}
	return r, nil
}

// do 在命名空间线程上执行 fn 并等它结束;stop 之后返回 errRunnerStopped。
func (r *nsRunner) do(fn func()) error {
	done := make(chan struct{})
	select {
	case r.reqs <- func() {
		defer close(done)
		fn()
	}:
	case <-r.done:
		return errRunnerStopped
	}
	<-done
	return nil
}

// stop 让线程退出并等它结束,再关掉命名空间文件。
func (r *nsRunner) stop() {
	close(r.done)
	<-r.exited
	_ = unix.Close(r.fd)
}

// dial 在命名空间里拨号。只接受 IP 字面量地址:按主机名拨号时标准库会在别的线程上做 DNS 查询,
// 那些线程在默认命名空间里。
func (r *nsRunner) dial(ctx context.Context, network, address string) (net.Conn, error) {
	if _, err := netip.ParseAddrPort(address); err != nil {
		return nil, model.Errorf(model.CodeInternal, "模拟终端只能按 IP 地址拨号，收到 %q", address)
	}
	var (
		conn net.Conn
		err  error
	)
	if rerr := r.do(func() { conn, err = (&net.Dialer{}).DialContext(ctx, network, address) }); rerr != nil {
		return nil, rerr
	}
	return conn, err
}

func addrString(a netip.Addr) string {
	if !a.IsValid() {
		return ""
	}
	return a.String()
}
