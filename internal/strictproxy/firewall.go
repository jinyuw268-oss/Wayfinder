package strictproxy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"wayfinder/internal/model"
)

const guardHeader = "# wayfinder strict guard v1 "
const guardTable = "wayfinder_strict"
const guardChain = "protect"
const namespaceTable = "wf_strict_device"
const leaseSeconds = 20

type identity struct {
	ID  string `json:"id"`
	IP  string `json:"ip"`
	MAC string `json:"mac"`
	// Config binds release eligibility to the last approved device settings.
	// The empty value is persisted for devices recovered from settings only.
	Config string `json:"config,omitempty"`
}

func identityOf(d model.StrictDevice) identity {
	raw, _ := json.Marshal(d)
	digest := sha256.Sum256(raw)
	return identity{ID: d.ID, IP: d.IP, MAC: d.MAC, Config: hex.EncodeToString(digest[:])}
}

func (r identity) sameDevice(p identity) bool {
	return r.ID == p.ID && r.IP == p.IP && r.MAC == p.MAC
}

func (r identity) validSeal() bool {
	if r.Config == "" {
		return true
	}
	b, err := hex.DecodeString(r.Config)
	return err == nil && len(b) == sha256.Size && strings.ToLower(r.Config) == r.Config
}

// The base chain is independent of the panel, the kernel and fw4. There is
// deliberately no host forwarding exception: protected traffic enters only
// the device's macvlan gateway, never an ordinary Wayfinder route.
func guardRules(items []identity) ([]byte, error) {
	items = append([]identity{}, items...)
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	seen := make(map[string]bool)
	for _, r := range items {
		ip, ipOK := validIPv4(r.IP)
		mac, macOK := canonicalMAC(r.MAC)
		if !idPattern.MatchString(r.ID) || !ipOK || ip.String() != r.IP || !macOK || mac != r.MAC || !r.validSeal() ||
			seen[r.ID] || seen[r.IP] || seen[r.MAC] {
			return nil, errors.New("防火墙设备记录有冲突或无效")
		}
		seen[r.ID], seen[r.IP], seen[r.MAC] = true, true, true
	}
	header, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s%s\nadd table inet %s\ndelete table inet %s\ntable inet %s {\n",
		guardHeader, header, guardTable, guardTable, guardTable)
	fmt.Fprintf(&b, " chain %s {\n  type filter hook prerouting priority -310; policy accept;\n", guardChain)
	for _, r := range items {
		fmt.Fprintf(&b, "  ip saddr %s counter drop\n  ether saddr %s counter drop\n", r.IP, r.MAC)
	}
	b.WriteString(" }\n}\n")
	return []byte(b.String()), nil
}

func readGuard(path string) ([]identity, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	hdr, _, ok := bytes.Cut(raw, []byte{'\n'})
	if !ok || !bytes.HasPrefix(hdr, []byte(guardHeader)) {
		return nil, errors.New("无法识别持久防火墙文件")
	}
	var items []identity
	if err := json.Unmarshal(hdr[len(guardHeader):], &items); err != nil {
		return nil, errors.New("无法读取持久防火墙设备记录")
	}
	known, err := guardRules(items)
	if err != nil || !bytes.Equal(known, raw) {
		return nil, errors.New("持久防火墙文件与设备记录不一致")
	}
	return items, nil
}

// writeSecret 写入同目录临时文件、同步后更名，不留下只写一半的防火墙或内核配置。
func writeSecret(path string, raw []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".strict-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(raw)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// instanceRules 必须在设置接口 up 或运行内核之前载入。只有录入的 IP/MAC 对允许被 tproxy；
// 非 TCP/UDP 和所有 IPv6 不转发。OUTPUT 只允许到设备的回包与第一个加密跳点的真实地址/端口。
func instanceRules(d model.StrictDevice, first netip.Addr, port uint16) (string, error) {
	id := identityOf(d)
	if _, err := guardRules([]identity{id}); err != nil {
		return "", err
	}
	if !first.Is4() || port == 0 {
		return "", errors.New("第一跳缺少允许的 IPv4 地址或端口")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "table inet %s {\n", namespaceTable)
	fmt.Fprintf(&b, " set ready { type ipv4_addr; flags timeout; timeout %ds; }\n", leaseSeconds)
	fmt.Fprintf(&b, " chain capture {\n  type filter hook prerouting priority -150; policy accept;\n"+
		"  iifname \"wfslan\" ip saddr %s ether saddr %s ip saddr @ready meta l4proto { tcp, udp } counter tproxy ip to 127.0.0.1:%d meta mark set 1 accept\n"+
		"  iifname \"wfslan\" ip saddr %s counter drop\n"+
		"  iifname \"wfslan\" ether saddr %s counter drop\n }\n", id.IP, id.MAC, transparentPort, id.IP, id.MAC)
	b.WriteString(" chain input {\n  type filter hook input priority 0; policy drop;\n" +
		"  iifname \"lo\" accept\n  meta mark 1 counter accept\n" +
		"  meta nfproto ipv4 ct state established,related accept\n }\n" +
		" chain forward {\n  type filter hook forward priority 0; policy drop;\n }\n")
	fmt.Fprintf(&b, " chain output {\n  type filter hook output priority 0; policy drop;\n"+
		"  oifname \"lo\" accept\n  ip daddr %s ip daddr @ready counter accept\n"+
		"  ip daddr %s meta l4proto { tcp, udp } th dport %d counter accept\n }\n}\n",
		id.IP, first, port)
	return b.String(), nil
}

func leaseRules(ip string, open bool) (string, error) {
	addr, ok := validIPv4(ip)
	if !ok || addr.String() != ip {
		return "", errors.New("无效的放行地址")
	}
	rules := "flush set inet " + namespaceTable + " ready\n"
	if open {
		rules += fmt.Sprintf("add element inet %s ready { %s timeout %ds }\n", namespaceTable, ip, leaseSeconds)
	}
	return rules, nil
}
