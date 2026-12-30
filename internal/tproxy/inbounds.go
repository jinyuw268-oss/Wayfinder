package tproxy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json/badoption"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/remote/directnet"
	"wayfinder/internal/routing"
	"wayfinder/internal/settings"
)

const (
	// passMarkField tun 入站上放行位扩展字段的键;取值同 TransparentProxyStatus.PassMark 的十六进制写法。
	passMarkField = "pass_mark"
	// directAnswerField tun 入站上直连应答扩展字段的键(内核 direct_answer 能力,选项见 doc.go「直连应答」)。
	directAnswerField = "direct_answer"
	// forceMACField / forceSourceField 在放行位和目的地排除之前仍进内核的来源(内核 force_source 能力)。
	forceMACField    = "force_mac_address"
	forceSourceField = "force_source_address"
	// directAnswerStateFile 直连应答放行集的存档文件名,放在内核工作目录(ports.Paths.KernelDir)下。
	directAnswerStateFile = "direct-answer.state"
	// directAnswerClearedFile 最近一次清空放行集的时刻,与存档放在同一目录(见 MarkDirectAnswerCleared)。
	directAnswerClearedFile = "direct-answer.cleared"
)

// directAnswerOptions tun 入站的 direct_answer 选项,字段与内核扩展一致。
type directAnswerOptions struct {
	Servers   []string `json:"servers"`
	StatePath string   `json:"state_path,omitempty"`
	Key       string   `json:"key,omitempty"`
}

// routing 的共享约定,做成变量供单元测试替换。
var (
	entrySets       = routing.EntrySets
	inRuleSet       = routing.InRuleSet
	activeOwnerUIDs = directnet.ActiveUIDs
)

func init() {
	kconfig.Register(inbounds{})
}

// inbounds 配置分段 "tproxy"(kconfig.StageInbounds):透明代理入口 tun-in、DNS 入站 dns-in、回环入站 local-in,
// 纯 tun 时另设 route.auto_detect_interface。不写任何防火墙规则:透明代理全部交给内核的 tun 与 auto_redirect。
type inbounds struct{}

func (inbounds) Name() string         { return "tproxy" }
func (inbounds) Stage() kconfig.Stage { return kconfig.StageInbounds }

func (inbounds) Contribute(ctx context.Context, in *kconfig.Input, cfg *kconfig.Config) error {
	doc := in.Settings
	tp, err := normalize(doc.TProxy) // 设置也可能来自备份恢复或迁移:生成前按保存时的规则再校验一遍
	if err != nil {
		return err
	}
	effective := statusOf(doc, sharedState).Effective
	var list []option.Inbound
	if effective != model.TProxyOff {
		tun, err := tunOptions(ctx, in, tp, effective == model.TProxyAutoRedirect)
		if err != nil {
			return err
		}
		list = append(list, option.Inbound{Type: C.TypeTun, Tag: kconfig.TagInboundTun, Options: tun})
	}
	if port := doc.Kernel.DNSInboundPort; port > 0 {
		listen, err := loopbackListen("dnsInboundPort", port)
		if err != nil {
			return err
		}
		list = append(list, option.Inbound{Type: C.TypeDirect, Tag: kconfig.TagInboundDNS,
			Options: &option.DirectInboundOptions{ListenOptions: listen}})
	}
	if port := doc.Kernel.LocalInboundPort; port > 0 {
		listen, err := loopbackListen("localInboundPort", port)
		if err != nil {
			return err
		}
		list = append(list, option.Inbound{Type: C.TypeMixed, Tag: kconfig.TagInboundLocal,
			Options: &option.HTTPMixedInboundOptions{ListenOptions: listen}})
	}

	cfg.Options.Inbounds = append(cfg.Options.Inbounds, list...)
	if effective == model.TProxyTun {
		// 纯 tun 没有 auto_redirect 的出站标记,内核自身的出站要绑定默认网卡,否则会被路由回 tun。
		if cfg.Options.Route == nil {
			cfg.Options.Route = &option.RouteOptions{}
		}
		cfg.Options.Route.AutoDetectInterface = true
	}
	passMark := ""
	if effective != model.TProxyOff && in.Has(model.CapPassMark) {
		cfg.Extend(kconfig.Extension{
			Capability: model.CapPassMark,
			Kind:       kconfig.TargetInbound,
			Tag:        kconfig.TagInboundTun,
			Path:       []string{passMarkField},
			Value:      passMarkHex,
		})
		passMark = passMarkHex
	}
	sharedState.setPassMark(passMark)
	// 内核报了 force_source 时,走代理或拒绝的来源在放行位和目的地排除之前仍进内核。没报就不写这两个字段,
	// 并在透明代理状态里标出缺这项能力。
	sharedState.setForceSourceMissing(effective == model.TProxyAutoRedirect && !in.Has(model.CapForceSource))
	if effective == model.TProxyAutoRedirect && in.Has(model.CapForceSource) {
		macs, prefixes, err := forceSourceLists(doc)
		if err != nil {
			return err
		}
		if len(macs) > 0 {
			cfg.Extend(kconfig.Extension{
				Capability: model.CapForceSource,
				Kind:       kconfig.TargetInbound,
				Tag:        kconfig.TagInboundTun,
				Path:       []string{forceMACField},
				Value:      macs,
			})
		}
		if len(prefixes) > 0 {
			cfg.Extend(kconfig.Extension{
				Capability: model.CapForceSource,
				Kind:       kconfig.TargetInbound,
				Tag:        kconfig.TagInboundTun,
				Path:       []string{forceSourceField},
				Value:      prefixes,
			})
		}
	}
	// 直连应答:内核要求同时有 auto_redirect 与 pass_mark(放行集靠入口的放行位起作用),纯 tun 与降级后不写。
	if effective == model.TProxyAutoRedirect && directAnswerOn(in) {
		opts, err := directAnswerOf(cfg, in)
		if err != nil {
			return err
		}
		if len(opts.Servers) > 0 {
			cfg.Extend(kconfig.Extension{
				Capability: model.CapDirectAnswer,
				Kind:       kconfig.TargetInbound,
				Tag:        kconfig.TagInboundTun,
				Path:       []string{directAnswerField},
				Value:      opts,
			})
		}
	}
	return nil
}

// directAnswerOn 报告生效方式为 auto_redirect 时 tun 入站是否带 direct_answer:设置开启,且内核同时具备
// direct_answer 与 pass_mark 能力(内核只在同时配了 pass_mark 时接受 direct_answer)。生成与 PredictEntry 共用。
func directAnswerOn(in *kconfig.Input) bool {
	return in.Settings.DNS.DirectAnswer && in.Has(model.CapDirectAnswer) && in.Has(model.CapPassMark)
}

// directAnswerOf 得出 tun 入站的 direct_answer 选项:servers 取 dns 段里已生成的直连 DNS(dns-direct 与它的
// __alt;dns 分段在本分段之前执行);state_path 在内核工作目录下,没有工作目录时不存档;key 见 directAnswerKey。
func directAnswerOf(cfg *kconfig.Config, in *kconfig.Input) (directAnswerOptions, error) {
	var opts directAnswerOptions
	dir := in.Paths.KernelDir
	if dir != "" {
		opts.StatePath = filepath.Join(dir, directAnswerStateFile)
	}
	if d := cfg.Options.DNS; d != nil {
		for _, s := range d.Servers {
			if s.Tag == kconfig.TagDNSDirect || strings.HasPrefix(s.Tag, kconfig.TagDNSDirect+kconfig.PrefixDNSAlt) {
				opts.Servers = append(opts.Servers, s.Tag)
			}
		}
	}
	key, err := directAnswerKey(in.Settings, directAnswerCleared(dir))
	if err != nil {
		return directAnswerOptions{}, err
	}
	opts.Key = key
	return opts, nil
}

// directAnswerKey 直连应答存档的钥匙:分流与 DNS 设置的指纹,加上最近一次清空放行集的时刻 cleared
// (sha256 前 16 字节的十六进制)。分流与 DNS 设置决定哪些域名由直连 DNS 回答,改过之后旧存档里的地址可能已经该走代理;
// 清空之前的地址正是用户要清掉的。两者有变化,内核看到钥匙与存档里的不同就不按存档恢复,内核没在运行时清空
// (收不到清空通知)也由此作废旧存档。
func directAnswerKey(doc *settings.Document, cleared string) (string, error) {
	b, err := json.Marshal(struct {
		Routing settings.Routing `json:"routing"`
		DNS     settings.DNS     `json:"dns"`
		Cleared string           `json:"cleared"`
	}{doc.Routing, doc.DNS, cleared})
	if err != nil {
		return "", model.Errorf(model.CodeInternal, "算不出直连应答的钥匙：%v", err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16]), nil
}

// directAnswerCleared 读最近一次清空的记录(内核工作目录下 direct-answer.cleared 的内容);没有工作目录或还没清空过时
// 为空。读不出时记一条警告,返回一个固定的值:钥匙因此与之前的都不同,宁可这一次不恢复存档,也不把清空前的地址恢复回来。
func directAnswerCleared(dir string) string {
	if dir == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, directAnswerClearedFile))
	switch {
	case err == nil:
		return strings.TrimSpace(string(b))
	case errors.Is(err, fs.ErrNotExist):
		return ""
	}
	slog.Warn("direct answer: last clear time unreadable; the kernel will not restore its archive", "err", err)
	return "unreadable"
}

// MarkDirectAnswerCleared 记下这一次清空直连应答放行集的时刻 at(写进内核工作目录下的 direct-answer.cleared,
// 先写临时文件再改名,权限 0600)。之后生成的配置里 direct_answer.key 随之改变:内核没在运行时清空,下次启动也不按
// 旧存档恢复放行集。没有内核工作目录时不存档,也就不必记,返回 false。dns 的清空接口使用。
func MarkDirectAnswerCleared(paths ports.Paths, at time.Time) (bool, error) {
	dir := paths.KernelDir
	if dir == "" {
		return false, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	f, err := os.CreateTemp(dir, "."+directAnswerClearedFile+".*")
	if err != nil {
		return false, err
	}
	tmp := f.Name()
	_, err = f.WriteString(at.UTC().Format(time.RFC3339Nano) + "\n")
	if err == nil {
		err = f.Chmod(0o600)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, filepath.Join(dir, directAnswerClearedFile))
	}
	if err != nil {
		_ = os.Remove(tmp)
		return false, err
	}
	return true, nil
}

// tunOptions 按已校验的设置生成 tun 入站;autoRedirect 为 true 时打开 auto_redirect 并带上标记、
// 入口地址集合与按 MAC 放行的终端(FakeIP 关闭时,见 entryBypassMACs)。
func tunOptions(ctx context.Context, in *kconfig.Input, tp settings.TProxy, autoRedirect bool) (*option.TunInboundOptions, error) {
	address := []netip.Prefix{netip.MustParsePrefix(tp.Tun.Inet4Address)}
	if tp.IPv6 {
		address = append(address, netip.MustParsePrefix(tp.Tun.Inet6Address))
	}
	o := &option.TunInboundOptions{
		InterfaceName: tp.Tun.InterfaceName,
		MTU:           uint32(tp.Tun.MTU),
		Address:       address,
		DNSMode:       dnsMode(in.Settings.DNS.Hijack),
		AutoRoute:     true,
		StrictRoute:   tp.Tun.StrictRoute,
		Stack:         tp.Tun.Stack,
		UDPTimeout:    option.UDPTimeoutCompat(time.Duration(tp.Tun.UDPTimeoutSec) * time.Second),
	}
	// Older auto_redirect builds encode pairs as intervals, so only issue
	// this exception to an exact-match kernel. Plain TUN uses uidrange.
	if !autoRedirect || in.Has(model.CapExactUID) {
		o.ExcludeUID = activeOwnerUIDs()
	}
	if !autoRedirect {
		return o, nil
	}
	marks, err := planMarks()
	if err != nil {
		return nil, err
	}
	include, exclude, err := entrySets(ctx, in)
	if err != nil {
		return nil, err
	}
	if len(include) == 0 && in.Settings.Routing.EntryMode == model.EntryWhitelist {
		slog.Warn("entry whitelist has no address set to send into the kernel (is FakeIP off?); everything enters the kernel instead")
	}
	macs, err := entryBypassMACs(in.Settings)
	if err != nil {
		return nil, err
	}
	o.AutoRedirect = true
	o.AutoRedirectInputMark = option.FwMark(marks.Input)
	o.AutoRedirectOutputMark = option.FwMark(marks.Output)
	o.AutoRedirectResetMark = option.FwMark(marks.Reset)
	o.RouteAddressSet = include
	o.RouteExcludeAddressSet = exclude
	o.ExcludeMACAddress = macs
	return o, nil
}

// dnsMode tun 自身的 DNS 劫持与 settings.DNS.Hijack 一致:开时 hijack(局域网发往 53 端口的查询在入口转给内核 DNS),
// 关时 disabled(tun 不劫持,DNS 按普通流量分流)。理由见 doc.go「DNS 劫持」。
func dnsMode(hijack bool) string {
	if hijack {
		return "hijack"
	}
	return "disabled"
}

// loopbackListen 内核设置里的回环入站端口;field 为它在内核设置里的 JSON 路径(dnsInboundPort / localInboundPort)。
func loopbackListen(field string, port int) (option.ListenOptions, error) {
	if port > 65535 {
		return option.ListenOptions{}, badField(field, "内核设置的端口须在 1–65535 之间，收到 %d", port)
	}
	addr := badoption.Addr(netip.AddrFrom4([4]byte{127, 0, 0, 1}))
	return option.ListenOptions{Listen: &addr, ListenPort: uint16(port)}, nil
}

// entryBypassMACs 写进 exclude_mac_address、在入口直接放行的 MAC:FakeIP 生效时一个也不写,否则为 bypassMACs 的结果。
// DNS 不分终端:FakeIP 生效时这些终端查询走代理的域名,从内核 DNS 拿到的也是 FakeIP 地址,只有进了内核才能换回域名;
// 在入口放行的连接发往 FakeIP 地址就打不开。所以这时它们也进内核,由 routing 的终端分流规则(source_mac_address → direct)
// 直连。MAC 写错时不论 FakeIP 开没开都报错。生成与 PredictEntry 共用。
func entryBypassMACs(doc *settings.Document) ([]string, error) {
	macs, err := bypassMACs(doc.Terminals)
	if err != nil || fakeIPInEffect(doc) {
		return nil, err
	}
	return macs, nil
}

// forceSourceLists 启用的、动作为走代理或拒绝的终端策略里,实际用来匹配来源的网卡地址和来源地址。
// 网卡地址已写入 exclude_mac_address 的不重复写入(那台终端仍在门口放行)。主机名在路由规则里只展开成主机名,
// 展不成网卡地址或地址,不写。地址段与更前面的直连策略重叠时仍写入:进内核后仍按原有规则顺序判定。
// 网卡地址写错时报错,与 bypassMACs 相同;读不出的地址不写,与路由规则不生成该条件相同。
func forceSourceLists(doc *settings.Document) (macs, prefixes []string, err error) {
	bypass, err := entryBypassMACs(doc)
	if err != nil {
		return nil, nil, err
	}
	bypassed := map[string]bool{}
	for _, m := range bypass {
		bypassed[m] = true
	}
	seenMAC := map[string]bool{}
	seenPrefix := map[string]bool{}
	for _, p := range doc.Terminals {
		if !p.Enabled || (p.Mode != model.TerminalExit && p.Mode != model.TerminalReject) {
			continue
		}
		for j, s := range p.Match.MACs {
			hw, parseErr := net.ParseMAC(strings.TrimSpace(s))
			if parseErr != nil || len(hw) != 6 {
				return nil, nil, badField(fmt.Sprintf("match.macs[%d]", j), "终端策略「%s」的 MAC 地址 %q 不合法", p.Name, s)
			}
			mac := hw.String()
			if seenMAC[mac] || bypassed[mac] {
				continue
			}
			seenMAC[mac] = true
			macs = append(macs, mac)
		}
		for _, s := range p.Match.IPs {
			prefix, ok := parseSourcePrefix(s)
			if !ok {
				continue
			}
			text := prefix.String()
			if seenPrefix[text] {
				continue
			}
			seenPrefix[text] = true
			prefixes = append(prefixes, text)
		}
	}
	return macs, prefixes, nil
}

// parseSourcePrefix 把终端策略里的 IP 或地址段换成与路由条件相同的前缀。读不出时返回 false。
func parseSourcePrefix(s string) (netip.Prefix, bool) {
	s = strings.TrimSpace(s)
	if p, err := netip.ParsePrefix(s); err == nil {
		if p.Addr().Is4In6() && p.Bits() >= 96 {
			p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
		}
		return p.Masked(), true
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, false
	}
	addr = addr.Unmap()
	return netip.PrefixFrom(addr, addr.BitLen()), true
}

// sourceForced 报告来源是否落在 forceSourceLists 给出的网卡地址或来源地址里。
func sourceForced(t routing.Target, macs, prefixes []string) bool {
	if t.SourceMAC != "" {
		if hw, err := net.ParseMAC(t.SourceMAC); err == nil && len(hw) == 6 {
			mac := hw.String()
			for _, m := range macs {
				if m == mac {
					return true
				}
			}
		}
	}
	if !t.SourceIP.IsValid() {
		return false
	}
	ip := t.SourceIP.Unmap()
	for _, s := range prefixes {
		p, err := netip.ParsePrefix(s)
		if err == nil && p.Contains(ip) {
			return true
		}
	}
	return false
}

// fakeIPInEffect FakeIP 是否生效:设置开启且透明代理不为 off,与 dns 包生成 dns-fakeip 的条件相同。
func fakeIPInEffect(doc *settings.Document) bool {
	return doc.DNS.FakeIP.Enabled && doc.TProxy.Mode != model.TProxyOff
}

// bypassMACs 终端策略里按首条命中可以在入口直接放行的 MAC:启用、动作为直连、按 MAC 识别(是否写进
// exclude_mac_address 见 entryBypassMACs)。
// 策略按数组顺序取第一条命中的;所以 MAC 已出现在前面启用的策略里时不放行(由前面那条决定),
// 前面有启用的非直连策略按 IP 或主机名识别时也不再放行任何 MAC(同一台终端可能先命中那条)。
// 这些终端仍由 routing 的终端分流规则在内核里处理。MAC 写错时的字段路径与 routing 保存终端策略时相同(match.macs[j]),
// 消息里带策略名。
func bypassMACs(policies []model.TerminalPolicy) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	shadowed := false
	for _, p := range policies {
		if !p.Enabled {
			continue
		}
		direct := p.Mode == model.TerminalDirect
		for j, s := range p.Match.MACs {
			hw, err := net.ParseMAC(strings.TrimSpace(s))
			if err != nil || len(hw) != 6 {
				return nil, badField(fmt.Sprintf("match.macs[%d]", j), "终端策略「%s」的 MAC 地址 %q 不合法", p.Name, s)
			}
			mac := hw.String()
			if seen[mac] {
				continue
			}
			seen[mac] = true
			if direct && !shadowed {
				out = append(out, mac)
			}
		}
		if !direct && (len(p.Match.IPs) > 0 || len(p.Match.Names) > 0) {
			shadowed = true
		}
	}
	return out, nil
}
