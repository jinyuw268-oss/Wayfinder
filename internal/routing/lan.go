package routing

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// 局域网终端的来源文件,做成变量供测试替换。
var (
	// leaseFile dnsmasq 的 DHCP 租约文件(OpenWrt 默认位置);同一路径写进 route.dhcp_lease_files,
	// 内核据此按主机名识别终端。
	leaseFile = "/tmp/dhcp.leases"
	// arpFile 内核的 IPv4 邻居表。
	arpFile = "/proc/net/arp"
)

type lease struct {
	ip   netip.Addr
	mac  string
	host string
}

type neighbor struct {
	ip  netip.Addr
	mac string
}

// readLeases 读取 dnsmasq 租约文件:每行「到期时间 MAC IP 主机名 客户端标识」,主机名未知时为 "*";
// DHCPv6 的行第二列是 IAID 而不是 MAC,MAC 留空。文件不存在按没有租约处理:旁路由上 DHCP 由主路由发放,
// 本机没有租约是常态。
func readLeases(path string) ([]lease, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []lease
	for line := range strings.SplitSeq(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		ip, err := netip.ParseAddr(f[2])
		if err != nil {
			continue
		}
		l := lease{ip: ip.Unmap()}
		if mac, ok := normalizeMAC(f[1]); ok {
			l.mac = mac
		}
		if f[3] != "*" {
			l.host = f[3]
		}
		out = append(out, l)
	}
	return out, nil
}

// readNeighbors 读取 /proc/net/arp:「IP 硬件类型 标志 MAC 掩码 网卡」,第一行是表头。
// 只取已完成(标志含 0x2)、MAC 非全零的 IPv4 条目。文件不存在按空表处理。
func readNeighbors(path string) ([]neighbor, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []neighbor
	for i, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 6 {
			continue
		}
		ip, err := netip.ParseAddr(f[0])
		if err != nil || !ip.Is4() {
			continue
		}
		flags, err := strconv.ParseUint(strings.TrimPrefix(f[2], "0x"), 16, 32)
		if err != nil || flags&0x2 == 0 {
			continue
		}
		mac, ok := normalizeMAC(f[3])
		if !ok || mac == "00:00:00:00:00:00" {
			continue
		}
		out = append(out, neighbor{ip: ip, mac: mac})
	}
	return out, nil
}

// leaseHostname 按 IP(优先)或 MAC 从租约里取终端的主机名;都对不上、主机名未知或租约读不出时为空串。
// 内核的 source_hostname 也只认租约里的主机名(route.dhcp_lease_files)。
func leaseHostname(ip netip.Addr, mac string) string {
	leases, err := readLeases(leaseFile)
	if err != nil {
		slog.Warn("routing: cannot read DHCP leases", "file", leaseFile, "err", err)
		return ""
	}
	ip = ip.Unmap()
	if ip.IsValid() {
		for _, l := range leases {
			if l.ip == ip && l.host != "" {
				return l.host
			}
		}
	}
	if mac != "" {
		for _, l := range leases {
			if l.mac == mac && l.host != "" {
				return l.host
			}
		}
	}
	return ""
}

// leaseHostnames 租约里的主机名(去重、保持顺序),供终端策略的主机名展开;读不出时记警告并返回空。
func leaseHostnames() []string {
	leases, err := readLeases(leaseFile)
	if err != nil {
		slog.Warn("routing: cannot read DHCP leases", "file", leaseFile, "err", err)
		return nil
	}
	var out []string
	for _, l := range leases {
		if l.host != "" && !slices.Contains(out, l.host) {
			out = append(out, l.host)
		}
	}
	return out
}

// lanClients 局域网终端:DHCP 租约与邻居表按 IP 合并(租约在前,邻居表补 MAC),按 IP 排序,
// 再按终端策略的顺序算出每台的生效策略。
func lanClients(ctx context.Context, in *kconfig.Input) ([]model.LanClient, error) {
	leases, err := readLeases(leaseFile)
	if err != nil {
		return nil, model.Errorf(model.CodeInternal, "DHCP 租约文件读不出：%v", err)
	}
	neighbors, err := readNeighbors(arpFile)
	if err != nil {
		return nil, model.Errorf(model.CodeInternal, "邻居表读不出：%v", err)
	}
	type row struct {
		ip netip.Addr
		c  model.LanClient
	}
	var rows []row
	byIP := map[netip.Addr]int{}
	hostByMAC := map[string]string{}
	for _, l := range leases {
		if l.mac != "" && l.host != "" && hostByMAC[l.mac] == "" {
			hostByMAC[l.mac] = l.host
		}
		if _, dup := byIP[l.ip]; dup {
			continue
		}
		byIP[l.ip] = len(rows)
		rows = append(rows, row{l.ip, model.LanClient{IP: l.ip.String(), MAC: l.mac, Hostname: l.host, Source: model.ClientFromDHCP}})
	}
	for _, n := range neighbors {
		if i, ok := byIP[n.ip]; ok {
			if rows[i].c.MAC == "" {
				rows[i].c.MAC = n.mac
			}
			continue
		}
		byIP[n.ip] = len(rows)
		rows = append(rows, row{n.ip, model.LanClient{IP: n.ip.String(), MAC: n.mac, Hostname: hostByMAC[n.mac], Source: model.ClientFromARP}})
	}
	slices.SortFunc(rows, func(a, b row) int { return a.ip.Compare(b.ip) })
	out := make([]model.LanClient, len(rows))
	for i := range rows {
		c := rows[i].c
		if j := slices.IndexFunc(in.Settings.StrictDevices, func(d model.StrictDevice) bool {
			return d.IP == c.IP || c.MAC != "" && d.MAC == c.MAC
		}); j >= 0 {
			d := in.Settings.StrictDevices[j]
			c.StrictDeviceID, c.PolicyName = d.ID, d.Name
			out[i] = c
			continue
		}
		if tp := terminalFor(in.Settings, rows[i].ip, c.MAC, c.Hostname); tp != nil {
			c.PolicyID, c.PolicyName, c.Mode = tp.ID, tp.Name, tp.Mode
			if tp.Mode == model.TerminalExit && tp.Exit != nil {
				name, err := exitName(ctx, in, *tp.Exit)
				if err != nil {
					return nil, err
				}
				c.ExitName = name
			}
		}
		out[i] = c
	}
	return out, nil
}

// terminalFor 按顺序找出第一条命中该终端的启用策略;与生成的 route.rules 一致:IP 段、MAC、主机名任一命中即命中,
// 主机名按通配比较(不区分大小写)。
func terminalFor(doc *settings.Document, ip netip.Addr, mac, host string) *model.TerminalPolicy {
	for i := range doc.Terminals {
		tp := &doc.Terminals[i]
		if tp.Enabled && terminalMatches(tp.Match, ip, mac, host) {
			return tp
		}
	}
	return nil
}

func terminalMatches(m model.TerminalMatch, ip netip.Addr, mac, host string) bool {
	for _, s := range m.IPs {
		if p, err := parsePrefixOrAddr(s); err == nil && ip.IsValid() && p.Contains(ip.Unmap()) {
			return true
		}
	}
	if mac != "" {
		for _, s := range m.MACs {
			if v, ok := normalizeMAC(s); ok && v == mac {
				return true
			}
		}
	}
	if host != "" {
		for _, p := range m.Names {
			if globMatch(p, host) {
				return true
			}
		}
	}
	return false
}

// exitName 出口的显示名(即内核标签);引用的对象已删除时为空(内核按拒绝处理),其他错误原样返回。
func exitName(ctx context.Context, in *kconfig.Input, ref model.ExitRef) (string, error) {
	name, err := kconfig.TagOf(ctx, in, ref)
	var me *model.Error
	if errors.As(err, &me) && me.Code == model.CodeBadRequest {
		return "", nil
	}
	return name, err
}
