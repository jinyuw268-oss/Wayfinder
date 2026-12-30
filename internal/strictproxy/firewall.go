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
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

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
	// A product trial's persisted owner survives service/host restart.
	// A receipt is compatible with an authorized seal; a hold never is.
	MaintenanceHold    string `json:"maintenanceHold,omitempty"`
	MaintenanceReceipt string `json:"maintenanceReceipt,omitempty"`
}

func identityOf(d model.StrictDevice) identity {
	raw, _ := json.Marshal(d)
	digest := sha256.Sum256(raw)
	return identity{ID: d.ID, IP: d.IP, MAC: d.MAC, Config: hex.EncodeToString(digest[:])}
}

func (r identity) sameDevice(p identity) bool {
	return r.ID == p.ID && r.IP == p.IP && r.MAC == p.MAC
}

var productOperationID = regexp.MustCompile(`^[A-Za-z0-9_-]{32}$`)

func (r identity) allows(d model.StrictDevice, v *observed, now time.Time) bool {
	want := identityOf(d)
	return r.MaintenanceHold == "" && r.sameDevice(want) && r.Config != "" && r.Config == want.Config &&
		(r.MaintenanceReceipt == "" || v.hasLiveProductLease(r.MaintenanceReceipt, now))
}

func (r identity) validSeal() bool {
	if r.MaintenanceHold != "" {
		return r.Config == "" && r.MaintenanceReceipt == "" && productOperationID.MatchString(r.MaintenanceHold)
	}
	if r.MaintenanceReceipt != "" && (r.Config == "" || !productOperationID.MatchString(r.MaintenanceReceipt)) {
		return false
	}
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
	_, err := writeSecretFile(path, raw, mode, true, false)
	return err
}

// writeSecretOwned returns the identity installed by this invocation, even
// when a later directory sync fails. An exclusive install never replaces a
// pre-existing path in a freshly reserved pair directory.
func writeSecretOwned(path string, raw []byte, mode os.FileMode, replace bool) (os.FileInfo, error) {
	return writeSecretFile(path, raw, mode, replace, true)
}

func writeSecretFile(path string, raw []byte, mode os.FileMode, replace, track bool) (os.FileInfo, error) {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".strict-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(raw)
	}
	if err == nil {
		err = f.Sync()
	}
	var installed os.FileInfo
	if err == nil && track {
		installed, err = f.Stat()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	if replace {
		err = os.Rename(f.Name(), path)
	} else {
		// Both names are within the same private directory. Link creates the
		// final name atomically and fails rather than overwriting an unknown one.
		err = os.Link(f.Name(), path)
	}
	if err != nil {
		return nil, err
	}
	if runtime.GOOS == "windows" {
		return installed, nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return installed, err
	}
	defer d.Close()
	return installed, d.Sync()
}

// instanceRules 必须在设置接口 up 或运行内核之前载入。只有录入的 IP/MAC 对允许被 tproxy；
// 非 TCP/UDP 和所有 IPv6 不转发。OUTPUT 只允许到设备的回包与第一个加密跳点的真实地址/端口。
func instanceRules(d model.StrictDevice, first netip.Addr, port uint16) (string, error) {
	if !first.Is4() || port == 0 {
		return "", errPair
	}
	return fixedInstanceRules(d, fmt.Sprintf("  ip daddr %s meta l4proto { tcp, udp } th dport %d counter accept\n", first, port))
}
func pairInstanceRules(d model.StrictDevice, r PairRoute) (string, error) {
	var rules strings.Builder
	if r.Device != d.ID || r.Nodes[0] != d.Failover.Primary || r.Nodes[1] != d.Failover.Standby {
		return "", errPair
	}
	for i, p := range r.Firewall {
		n := r.Nodes[i]
		if p.Address.String() != n.Server || p.Port != n.Port || p.Transport != [2]string{"tcp", "udp"}[i] {
			return "", errPair
		}
		fmt.Fprintf(&rules, "  ip daddr %s %s dport %d counter accept\n", p.Address, p.Transport, p.Port)
	}
	return instanceFirewall(d, rules.String(), true)
}
func fixedInstanceRules(d model.StrictDevice, approved string) (string, error) {
	return instanceFirewall(d, approved, false)
}

func instanceFirewall(d model.StrictDevice, approved string, pair bool) (string, error) {
	id := identityOf(d)
	if _, err := guardRules([]identity{id}); err != nil {
		return "", err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "table inet %s {\n", namespaceTable)
	ingress, egress := "ip saddr @ready", "ip daddr @ready"
	if pair {
		// Clear inherited marks before the per-namespace lease hooks. No
		// ready-set writer, including the single-exit one, can open this path.
		b.WriteString(" chain scrub_in { type filter hook prerouting priority -170; policy accept; meta mark set 0; }\n" +
			" chain scrub_out { type filter hook output priority -20; policy accept; meta mark set 0; }\n")
		ingress, egress = "meta mark 0x57465001", "meta mark 0x57465001 meta mark set 0"
	} else {
		fmt.Fprintf(&b, " set ready { type ipv4_addr; flags timeout; timeout %ds; }\n", leaseSeconds)
	}
	fmt.Fprintf(&b, " chain capture {\n  type filter hook prerouting priority -150; policy accept;\n"+
		"  iifname \"wfslan\" ip saddr %s ether saddr %s %s meta l4proto { tcp, udp } counter tproxy ip to 127.0.0.1:%d meta mark set 1 accept\n"+
		"  iifname \"wfslan\" ip saddr %s counter drop\n"+
		"  iifname \"wfslan\" ether saddr %s counter drop\n }\n", id.IP, id.MAC, ingress, transparentPort, id.IP, id.MAC)
	b.WriteString(" chain input {\n  type filter hook input priority 0; policy drop;\n" +
		"  iifname \"lo\" accept\n  meta mark 1 counter accept\n" +
		"  meta nfproto ipv4 ct state established,related accept\n }\n" +
		" chain forward {\n  type filter hook forward priority 0; policy drop;\n }\n")
	fmt.Fprintf(&b, " chain output {\n  type filter hook output priority 0; policy drop;\n"+
		"  oifname \"lo\" accept\n  ip daddr %s %s counter accept\n"+
		"%s }\n}\n", id.IP, egress, approved)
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
