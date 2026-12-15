// Package strictproxy 管理每台严格设备的独立网关、阻断与出口；不调用普通内核的直连兜底。
package strictproxy

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strings"
	"unicode/utf8"

	"wayfinder/internal/model"
)

const maxDevices = 8

var ifacePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}$`)
var idPattern = regexp.MustCompile(`^[a-f0-9]{16}$`)

func bad(field, message string) *model.Error {
	return model.Errorf(model.CodeBadRequest, "%s：%s", field, message)
}

func newID() string {
	var v [8]byte
	rand.Read(v[:])
	return hex.EncodeToString(v[:])
}

func validIPv4(s string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(strings.TrimSpace(s))
	return ip, err == nil && ip.Is4() && ip.IsPrivate()
}

func canonicalMAC(s string) (string, bool) {
	hw, err := net.ParseMAC(strings.TrimSpace(s))
	if err != nil || len(hw) != 6 || hw[0]&1 != 0 || hw.String() == "00:00:00:00:00:00" {
		return "", false
	}
	return hw.String(), true
}

func validHost(p netip.Prefix, ip netip.Addr) bool {
	if !p.Contains(ip) || p.Masked().Addr() == ip {
		return false
	}
	host := binary.BigEndian.Uint32(ip.AsSlice()) & (^uint32(0) >> uint(p.Bits()))
	return host != 0 && host != (^uint32(0)>>uint(p.Bits()))
}

func normalize(d model.StrictDeviceInput) (model.StrictDeviceInput, error) {
	d.Name = strings.TrimSpace(d.Name)
	if d.Name == "" || !utf8.ValidString(d.Name) || utf8.RuneCountInString(d.Name) > 64 || strings.ContainsAny(d.Name, "\x00\r\n") {
		return d, bad("name", "请输入 1 至 64 个字符的设备名")
	}
	ip, ok := validIPv4(d.IP)
	if !ok {
		return d, bad("ip", "设备须使用固定的局域网 IPv4 地址")
	}
	d.IP = ip.String()
	d.MAC, ok = canonicalMAC(d.MAC)
	if !ok {
		return d, bad("mac", "需要设备固定的单播 MAC 地址")
	}
	d.Interface = strings.TrimSpace(d.Interface)
	if !ifacePattern.MatchString(d.Interface) || d.Interface == "lo" || strings.HasPrefix(d.Interface, "wfsp") {
		return d, bad("interface", "请输入 OpenWrt 局域网接口（如 br-lan）")
	}
	p, err := netip.ParsePrefix(strings.TrimSpace(d.GatewayCIDR))
	if err != nil || !p.Addr().Is4() || !p.Addr().IsPrivate() || p.Bits() < 8 || p.Bits() > 30 ||
		!validHost(p, p.Addr()) || !validHost(p, ip) || p.Addr() == ip {
		return d, bad("gatewayCIDR", "需为同网段、不同于设备的可用专用网关，如 10.23.45.253/24")
	}
	d.GatewayCIDR = p.String()
	u, ok := validIPv4(d.Upstream)
	if !ok || !validHost(p, u) || u == p.Addr() || u == ip {
		return d, bad("upstream", "需为同网段的爱快路由地址，且不同于设备和专用网关")
	}
	d.Upstream = u.String()
	if (d.Exit.Kind != model.RefNode && d.Exit.Kind != model.RefChain) || strings.TrimSpace(d.Exit.ID) == "" || len(d.Exit.ID) > 200 {
		return d, bad("exit", "请选择一个固定节点或固定链式代理（不允许直连、自动组或兜底）")
	}
	if d.KeyCheck != model.StrictVerifyTLS && d.KeyCheck != model.StrictVerifyPinned {
		return d, bad("keyCheck", "请选择标准身份校验或公钥固定校验")
	}
	return d, nil
}

func gatewayAddr(cidr string) string {
	p, _ := netip.ParsePrefix(cidr)
	return p.Addr().String()
}

func gatewayMAC(id string) string {
	h := sha256.Sum256([]byte(id))
	return fmt.Sprintf("02:%02x:%02x:%02x:%02x:%02x", h[0], h[1], h[2], h[3], h[4])
}

func conflict(d model.StrictDevice, all []model.StrictDevice) bool {
	g := gatewayAddr(d.GatewayCIDR)
	for _, x := range all {
		if x.ID == d.ID {
			continue
		}
		xg := gatewayAddr(x.GatewayCIDR)
		if x.IP == d.IP || x.MAC == d.MAC || xg == g || xg == d.IP || x.IP == g ||
			x.Upstream == g || xg == d.Upstream || x.Upstream == d.IP || x.IP == d.Upstream ||
			gatewayMAC(x.ID) == gatewayMAC(d.ID) || gatewayMAC(x.ID) == d.MAC || x.MAC == gatewayMAC(d.ID) {
			return true
		}
	}
	return gatewayMAC(d.ID) == d.MAC
}
