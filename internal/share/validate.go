package share

// 共享网络的校验。接口保存时经 validate 全部执行(见 servers.go);生成内核配置时对每个启用的共享网络
// 再做字段、名称与端口三项,不合格的跳过(见 inbounds.go)。错误一律是给人看的 *model.Error,只指出字段,
// 不带密码。

import (
	"context"
	"encoding/base64"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// maxNameLen 名称最多的字符数。
const maxNameLen = 64

// ssMethod 一种 shadowsocks 服务端加密方式;keyLen 是 2022 系列要求的密钥字节数,其他方式为 0。
type ssMethod struct {
	name   string
	keyLen int
}

// ssMethods 上游内核 sing-box v1.14.1 的 shadowsocks 入站支持的加密方式。固定列表,与上游选项类型
// ShadowsocksInboundOptions.Method 的取值表一致(测试里核对);不含不加密的 none:共享网络必须有密码。
var ssMethods = []ssMethod{
	{"2022-blake3-aes-128-gcm", 16},
	{"2022-blake3-aes-256-gcm", 32},
	{"2022-blake3-chacha20-poly1305", 32},
	{"aes-128-gcm", 0},
	{"aes-192-gcm", 0},
	{"aes-256-gcm", 0},
	{"chacha20-ietf-poly1305", 0},
	{"xchacha20-ietf-poly1305", 0},
}

func bad(format string, args ...any) *model.Error {
	return model.Errorf(model.CodeBadRequest, format, args...)
}

func conflict(format string, args ...any) *model.Error {
	return model.Errorf(model.CodeConflict, format, args...)
}

func notFound(id string) *model.Error {
	return model.Errorf(model.CodeNotFound, "共享网络不存在：%s", clip(id, 40))
}

// clip 把回显给人看的片段截到 n 个字符以内。
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// validate 校验并规整接口提交的共享网络 in,返回要保存的副本(id 由调用方填)。at 是被替换的那一项在
// doc.SharedServers 里的位置,新增时为 -1;nodes 见 knownNodes。
// 顺序:沿用占位密码 → 字段 → 出口 → 名称冲突 → 端口冲突(只在本条启用时检查,停用的不占端口)。
func validate(doc *settings.Document, in model.SharedServer, at int, nodes nodeSet) (model.SharedServer, error) {
	s := in
	s.Users = slices.Clone(in.Users)
	others := doc.SharedServers
	var old *model.SharedServer
	if at >= 0 {
		old = &doc.SharedServers[at]
		others = slices.Delete(slices.Clone(others), at, at+1)
	}
	if err := keepPasswords(&s, old); err != nil {
		return s, err
	}
	if err := checkFields(&s); err != nil {
		return s, err
	}
	if err := checkExit(doc, &s, nodes); err != nil {
		return s, err
	}
	if err := nameConflict(others, s); err != nil {
		return s, err
	}
	if s.Enabled {
		if err := portConflict(doc.Kernel, others, s); err != nil {
			return s, err
		}
	}
	return s, nil
}

// listenAddr 取监听地址:空表示 0.0.0.0;否则须为 IP 字面量,IPv4 映射的 IPv6 地址按 IPv4 处理。
func listenAddr(listen string) (netip.Addr, error) {
	if listen == "" {
		return netip.IPv4Unspecified(), nil
	}
	a, err := netip.ParseAddr(listen)
	if err != nil {
		return netip.Addr{}, err
	}
	return a.Unmap(), nil
}

// checkFields 规整并校验字段(不含出口):名称去首尾空白,监听地址写成规范形式。
func checkFields(s *model.SharedServer) error {
	s.Name = strings.TrimSpace(s.Name)
	switch n := utf8.RuneCountInString(s.Name); {
	case n == 0:
		return bad("名称（name）不能为空")
	case n > maxNameLen:
		return bad("名称（name）不能超过 %d 个字符", maxNameLen)
	}
	if strings.ContainsFunc(s.Name, unicode.IsControl) {
		return bad("名称（name）不能含控制字符")
	}
	switch s.Type {
	case model.SharedShadowsocks, model.SharedSOCKS, model.SharedHTTP, model.SharedMixed:
	default:
		return bad("类型（type）须为 shadowsocks、socks、http 或 mixed")
	}
	addr, err := listenAddr(s.Listen)
	if err != nil {
		return bad("监听地址（listen）须为 IP 地址，如 0.0.0.0、:: 或局域网地址；不填为 0.0.0.0")
	}
	s.Listen = addr.String()
	if s.Port < 1 || s.Port > 65535 {
		return bad("端口（port）须在 1–65535 之间")
	}
	if s.Type == model.SharedShadowsocks {
		return checkShadowsocks(s)
	}
	if s.Method != "" {
		return bad("加密方式（method）只用于 shadowsocks，%s 须留空", s.Type)
	}
	seen := make(map[string]bool, len(s.Users))
	for i, u := range s.Users {
		switch {
		case strings.TrimSpace(u.Name) == "":
			return bad("用户名（users[%d].name）不能为空", i)
		case seen[u.Name]:
			return bad("用户名（users[%d].name）与前面的用户重复", i)
		case u.Password == "":
			return bad("密码（users[%d].password）不能为空", i)
		}
		seen[u.Name] = true
	}
	return nil
}

func checkShadowsocks(s *model.SharedServer) error {
	i := slices.IndexFunc(ssMethods, func(m ssMethod) bool { return m.name == s.Method })
	if i < 0 {
		names := make([]string, len(ssMethods))
		for j, m := range ssMethods {
			names[j] = m.name
		}
		return bad("加密方式（method）须为 %s 之一", strings.Join(names, "、"))
	}
	if len(s.Users) != 1 {
		return bad("shadowsocks 须恰好有一个用户（users），它的密码就是连接密码")
	}
	pw := s.Users[0].Password
	if pw == "" {
		return bad("密码（users[0].password）不能为空")
	}
	if n := ssMethods[i].keyLen; n > 0 {
		if k, err := base64.StdEncoding.DecodeString(pw); err != nil || len(k) != n {
			return bad("%s 的密码（users[0].password）须为 %d 字节随机密钥的 base64", s.Method, n)
		}
	}
	return nil
}

// keepPasswords 把占位密码(settings.Redacted)换回同名用户原来的密码;old 为 nil(新增)或原设置里
// 没有同名用户时回 400。
func keepPasswords(s *model.SharedServer, old *model.SharedServer) error {
	for i := range s.Users {
		u := &s.Users[i]
		if u.Password != settings.Redacted {
			continue
		}
		j := -1
		if old != nil {
			j = slices.IndexFunc(old.Users, func(o model.ServerUser) bool { return o.Name == u.Name })
		}
		if j < 0 {
			return bad("密码（users[%d].password）是占位值，原设置里没有同名用户可以沿用，请填写密码", i)
		}
		u.Password = old.Users[j].Password
	}
	return nil
}

// nodeSet 当前节点 id 的集合;为 nil 表示取不到节点数据,不核对节点出口。
type nodeSet map[string]bool

// knownNodes 出口是节点时经 ports.NodeSource 取当前节点 id;NodeSource 未接线或报错时返回 nil,跳过这一项
// 核对,不让保存失败。NodeSource 可能要读设置存储,所以在 Store.Update 之前(锁外)调用。
func knownNodes(ctx context.Context, exit *model.ExitRef) nodeSet {
	if exit == nil || exit.Kind != model.RefNode {
		return nil
	}
	src, err := ports.Use[ports.NodeSource](ctx)
	if err != nil {
		logger().Debug("node source not available; node exit not checked", "err", err)
		return nil
	}
	nodes, err := src.Nodes(ctx)
	if err != nil {
		logger().Warn("node list not available; node exit not checked", "err", err)
		return nil
	}
	set := make(nodeSet, len(nodes))
	for _, n := range nodes {
		set[n.Node.ID] = true
	}
	return set
}

// checkExit 校验出口引用:种类限定;节点组须在当前设置里存在;链式代理须存在且启用(停用的视同不存在);
// 节点在 nodes 不为 nil 时核对;直连 / 拒绝不带 id。节点组没有停用开关(Hidden 只影响代理页展示)。
func checkExit(doc *settings.Document, s *model.SharedServer, nodes nodeSet) error {
	if s.Exit == nil {
		return nil
	}
	e := *s.Exit
	switch e.Kind {
	case model.RefDirect, model.RefReject:
		e.ID = ""
	case model.RefGroup, model.RefChain, model.RefNode:
		if e.ID == "" {
			return bad("出口（exit.id）不能为空")
		}
	default:
		return bad("出口（exit.kind）须为 group、chain、node、direct 或 reject")
	}
	switch e.Kind {
	case model.RefGroup:
		if !slices.ContainsFunc(doc.Groups, func(g model.Group) bool { return g.ID == e.ID }) {
			return bad("出口（exit.id）引用的节点组不存在：%s", clip(e.ID, 40))
		}
	case model.RefChain:
		c, ok := findChain(doc, e.ID)
		switch {
		case !ok:
			return bad("出口（exit.id）引用的链式代理不存在：%s", clip(e.ID, 40))
		case !c.Enabled:
			return bad("出口（exit.id）引用的链式代理已停用：%s", clip(c.Name, maxNameLen))
		}
	case model.RefNode:
		if nodes != nil && !nodes[e.ID] {
			return bad("出口（exit.id）引用的节点不存在：%s", clip(e.ID, 40))
		}
	}
	s.Exit = &e
	return nil
}

// findChain 按 id 找设置里的链式代理。
func findChain(doc *settings.Document, id string) (model.Chain, bool) {
	i := slices.IndexFunc(doc.Chains, func(c model.Chain) bool { return c.ID == id })
	if i < 0 {
		return model.Chain{}, false
	}
	return doc.Chains[i], true
}

// nameConflict s(已经 checkFields)的名称与 others 里的某个共享网络相同(去首尾空白、大小写不敏感)时回 409。
func nameConflict(others []model.SharedServer, s model.SharedServer) error {
	for _, o := range others {
		if strings.EqualFold(strings.TrimSpace(o.Name), s.Name) {
			return conflict("名称（name）已被另一个共享网络使用：%s", clip(o.Name, maxNameLen))
		}
	}
	return nil
}

// kernelPort 内核自己占用的一个端口。
type kernelPort struct {
	port int
	what string
}

// kernelPorts 内核回环入站、DNS 入站与管理接口的端口;没设置的不列。
func kernelPorts(k settings.Kernel) []kernelPort {
	var out []kernelPort
	if k.LocalInboundPort > 0 {
		out = append(out, kernelPort{k.LocalInboundPort, "内核回环入站（kernel.localInboundPort）"})
	}
	if k.DNSInboundPort > 0 {
		out = append(out, kernelPort{k.DNSInboundPort, "内核 DNS 入站（kernel.dnsInboundPort）"})
	}
	if _, p, err := net.SplitHostPort(k.ClashAPIListen); err == nil {
		if n, err := strconv.Atoi(p); err == nil && n > 0 {
			out = append(out, kernelPort{n, "内核管理接口（kernel.clashApiListen）"})
		}
	}
	return out
}

// portConflict s(已经 checkFields)的端口与内核自己的端口相同,或与 others 里已启用的共享网络端口相同且
// 监听地址重叠时回 409。
func portConflict(k settings.Kernel, others []model.SharedServer, s model.SharedServer) error {
	for _, kp := range kernelPorts(k) {
		if kp.port == s.Port {
			return conflict("端口（port）%d 已被%s使用", s.Port, kp.what)
		}
	}
	addr, err := listenAddr(s.Listen)
	if err != nil {
		return bad("监听地址（listen）须为 IP 地址")
	}
	for _, o := range others {
		if !o.Enabled || o.Port != s.Port {
			continue
		}
		if oa, err := listenAddr(o.Listen); err == nil && overlaps(addr, oa) {
			return conflict("端口（port）%d 已被共享网络「%s」使用（监听地址重叠）", s.Port, clip(o.Name, maxNameLen))
		}
	}
	return nil
}

// overlaps 报告两个监听地址在同一端口上是否冲突:内核把 0.0.0.0 只监听在 IPv4 上(覆盖全部 IPv4 地址),
// 把 :: 监听为双栈(覆盖全部地址);具体地址只与自己相同的地址冲突。
func overlaps(a, b netip.Addr) bool {
	switch {
	case a == b:
		return true
	case a == netip.IPv6Unspecified() || b == netip.IPv6Unspecified():
		return true
	case a == netip.IPv4Unspecified():
		return b.Is4()
	case b == netip.IPv4Unspecified():
		return a.Is4()
	default:
		return false
	}
}
