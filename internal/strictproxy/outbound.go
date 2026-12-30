package strictproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

const (
	transparentPort = 15081
	probePort       = 15082
	dnsProbePort    = 15083
	clashPort       = 15084
)

type kernelConfig struct {
	domainInstall *domainLaunchExpectation
	json          []byte
	first         netip.Addr
	port          uint16
	exitName      string
}

type resolveHost func(context.Context, string) (netip.Addr, error)

func lookupIPv4(ctx context.Context, host string) (netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Is4() && ip.IsGlobalUnicast() {
			return ip, nil
		}
		return netip.Addr{}, errors.New("不支持的第一跳地址")
	}
	if strings.ContainsAny(host, "/\\ :@[]") || host == "" {
		return netip.Addr{}, errors.New("第一跳主机名无效")
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if err != nil {
		return netip.Addr{}, errors.New("查询第一跳地址失败")
	}
	for _, ip := range ips {
		if ip.Is4() && ip.IsGlobalUnicast() {
			return ip, nil
		}
	}
	return netip.Addr{}, errors.New("第一跳没有 IPv4 地址")
}

func selectHops(doc *settings.Document, ref model.ExitRef) (ids []string, name string, err error) {
	seen := make(map[string]bool)
	var walk func(model.ExitRef) error
	walk = func(r model.ExitRef) error {
		if len(ids) >= 8 || r.ID == "" {
			return errors.New("跳点数量或标识无效")
		}
		switch r.Kind {
		case model.RefNode:
			ids = append(ids, r.ID)
			return nil
		case model.RefChain:
			if seen[r.ID] || len(seen) >= 8 {
				return errors.New("链式代理存在依赖环或层数过多")
			}
			seen[r.ID] = true
			for _, c := range doc.Chains {
				if c.ID != r.ID {
					continue
				}
				if name == "" {
					name = c.Name
				}
				if !c.Enabled || len(c.Hops) < 2 {
					return errors.New("所选链式代理已停用或不完整")
				}
				for i, h := range c.Hops {
					if i > 0 && h.Kind != model.RefNode {
						return errors.New("链式代理的后续跳点必须是节点")
					}
					if err := walk(h); err != nil {
						return err
					}
				}
				delete(seen, r.ID)
				return nil
			}
			return errors.New("所选链式代理不存在")
		default:
			return errors.New("严格设备不能使用直连、拒绝或可回退的节点组作为跳点")
		}
	}
	err = walk(ref)
	return ids, name, err
}

func nonempty(v any) bool {
	switch x := v.(type) {
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	default:
		return false
	}
}

func checkTrust(ob map[string]any, first bool, keyCheck model.StrictKeyCheck) error {
	typ, _ := ob["type"].(string)
	switch typ {
	case "shadowsocks", "vmess", "vless", "trojan", "hysteria", "hysteria2", "tuic", "anytls", "ssh", "socks", "http":
	default:
		return errors.New("此节点协议不支持独立严格模式")
	}
	tls, _ := ob["tls"].(map[string]any)
	on, _ := tls["enabled"].(bool)
	insecure, _ := tls["insecure"].(bool)
	if insecure || nonempty(ob["plugin"]) {
		return errors.New("不允许跳过身份校验或启用额外代理插件")
	}
	reality, _ := tls["reality"].(map[string]any)
	realityOn, _ := reality["enabled"].(bool)
	pinned := typ == "ssh" && nonempty(ob["host_key"]) ||
		on && (nonempty(tls["certificate_public_key_sha256"]) || realityOn && nonempty(reality["public_key"]))
	if typ == "ssh" && !pinned || keyCheck == model.StrictVerifyPinned && !pinned {
		return errors.New("跳点没有配置要求的服务端公钥")
	}
	if !first || on && typ != "socks" || typ == "ssh" && pinned {
		return nil
	}
	if typ == "shadowsocks" {
		switch ob["method"] {
		case "aes-128-gcm", "aes-192-gcm", "aes-256-gcm", "chacha20-ietf-poly1305", "xchacha20-ietf-poly1305",
			"2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305":
			return nil
		}
	}
	return errors.New("第一跳必须是已验证身份的加密连接或 AEAD Shadowsocks")
}

func buildConfig(ctx context.Context, doc *settings.Document, d model.StrictDevice, nodes []ports.NodeDefinition, resolve resolveHost) (kernelConfig, error) {
	return buildConfigWithDomainPlan(ctx, doc, d, nodes, resolve, nil, nil)
}

func buildConfigBase(ctx context.Context, doc *settings.Document, d model.StrictDevice, nodes []ports.NodeDefinition, resolve resolveHost) (kernelConfig, error) {
	var out kernelConfig
	ids, name, err := selectHops(doc, d.Exit)
	if err != nil {
		return out, err
	}
	defs := make(map[string]ports.NodeDefinition, len(nodes))
	ambiguous := map[string]bool{}
	for _, n := range nodes {
		if _, exists := defs[n.Node.ID]; exists {
			ambiguous[n.Node.ID] = true
		}
		defs[n.Node.ID] = n
	}
	objs := make([]map[string]any, 0, len(ids))
	for i, id := range ids {
		atHop := func(e error) error {
			if ambiguous[id] {
				return e
			}
			return &hopConfigError{cause: e, nodes: ids, position: i + 1}
		}
		def, ok := defs[id]
		if !ok || def.Endpoint {
			return out, atHop(fmt.Errorf("第 %d 跳已删除、停用或不能用于严格模式", i+1))
		}
		if name == "" {
			name = def.Node.Name
		}
		var ob map[string]any
		raw := json.NewDecoder(strings.NewReader(string(def.Outbound)))
		raw.UseNumber()
		if err := raw.Decode(&ob); err != nil || ob == nil {
			return out, atHop(fmt.Errorf("第 %d 跳定义无效", i+1))
		}
		if err := checkTrust(ob, i == 0, d.KeyCheck); err != nil {
			return out, atHop(fmt.Errorf("第 %d 跳：%w", i+1, err))
		}
		if nonempty(ob["detour"]) || nonempty(ob["private_key_path"]) {
			return out, atHop(fmt.Errorf("第 %d 跳依赖外部出站或密钥文件", i+1))
		}
		// 不复用普通内核的拨号接口、标记或域名查询设置。后续跳点的连接经上个跳点，
		// 域名由接到拨号请求的上一跳解释，而不是交给本地 DNS。
		for _, key := range []string{"domain_resolver", "domain_strategy", "bind_interface", "inet4_bind_address",
			"inet6_bind_address", "routing_mark", "netns", "network_strategy", "network_type", "fallback_network_type"} {
			delete(ob, key)
		}
		hostname, _ := ob["server"].(string)
		port, _ := ob["server_port"].(json.Number)
		n, err := strconv.ParseUint(string(port), 10, 16)
		if err != nil || n == 0 || strings.TrimSpace(hostname) == "" {
			return out, atHop(fmt.Errorf("第 %d 跳的地址或端口无效", i+1))
		}
		if i == 0 {
			ip, err := resolve(ctx, hostname)
			if err != nil || !ip.Is4() || ip.String() == d.IP || ip.String() == gatewayAddr(d.GatewayCIDR) {
				return out, atHop(errors.New("无法取得允许的第一跳 IPv4 地址"))
			}
			out.first, out.port = ip, uint16(n)
			if tls, _ := ob["tls"].(map[string]any); tls != nil && !nonempty(tls["server_name"]) {
				tls["server_name"] = hostname
			}
			ob["server"] = ip.String()
		} else {
			ob["detour"] = fmt.Sprintf("wfs-hop-%d", i)
		}
		ob["tag"] = fmt.Sprintf("wfs-hop-%d", i+1)
		objs = append(objs, ob)
	}
	final := fmt.Sprintf("wfs-hop-%d", len(objs))
	out.exitName = name
	out.json, err = json.Marshal(map[string]any{
		"log": map[string]any{"disabled": true},
		"inbounds": []any{
			map[string]any{"type": "tproxy", "tag": "device-in", "listen": "0.0.0.0", "listen_port": transparentPort},
			map[string]any{"type": "mixed", "tag": "probe-in", "listen": "127.0.0.1", "listen_port": probePort},
			map[string]any{"type": "direct", "tag": "dns-probe-in", "listen": "127.0.0.1", "listen_port": dnsProbePort},
		},
		"outbounds": objs,
		"route": map[string]any{
			"rules": []any{
				map[string]any{"inbound": []string{"dns-probe-in"}, "action": "hijack-dns"},
				map[string]any{"inbound": []string{"device-in"}, "port": []int{53}, "action": "hijack-dns"},
			},
			"final": final,
		},
		"dns": map[string]any{
			"strategy": "ipv4_only", "final": "wfs-dns",
			"servers": []any{map[string]any{"type": "https", "tag": "wfs-dns", "server": "1.1.1.1",
				"server_port": 443, "path": "/dns-query", "detour": final,
				"tls": map[string]any{"enabled": true, "server_name": "cloudflare-dns.com"}}},
		},
		"experimental": map[string]any{"clash_api": map[string]any{"external_controller": fmt.Sprintf("127.0.0.1:%d", clashPort)}},
	})
	if err != nil {
		return kernelConfig{}, errors.New("生成独立内核配置失败")
	}
	return out, nil
}
