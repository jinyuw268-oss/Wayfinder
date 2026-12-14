//go:build linux

package tun

import (
	"net"
	"net/netip"

	"github.com/sagernet/nftables"
	"github.com/sagernet/nftables/expr"
)

// 来源强制进内核。force_mac_address / force_source_address 非空时,在每条排除链的最前面加匹配:
// 来源网卡地址或来源地址命中就转到同名的 _force 链,在那里做这条链原本放行之后才会做的进入动作
// (DNS 劫持、不可达、TCP 重定向、标记)。没命中的包不进这条链,后面的规则与没写这两个字段时逐条相同。
// 网卡地址只在 prerouting 上匹配(输出链没有来源网卡地址)。两个字段都空时一条规则也不加。

func (r *autoRedirect) wayfinderForceEnter(nft *nftables.Conn, table *nftables.Table, chain *nftables.Chain) error {
	var macs []net.HardwareAddr
	if chain.Hooknum == nftables.ChainHookPrerouting {
		macs = r.tunOptions.ForceMACAddress
	}
	var v4, v6 []netip.Prefix
	for _, prefix := range r.tunOptions.ForceSourceAddress {
		if !prefix.IsValid() {
			continue
		}
		prefix = prefix.Masked()
		switch {
		case prefix.Addr().Is4():
			v4 = append(v4, prefix)
		case prefix.Addr().Is6():
			v6 = append(v6, prefix)
		}
	}
	if len(macs) == 0 && len(v4) == 0 && len(v6) == 0 {
		return nil
	}
	force := nft.AddChain(&nftables.Chain{
		Name:  chain.Name + "_force",
		Table: table,
	})
	if err := r.wayfinderAddForceMatches(nft, table, chain, force.Name, macs, v4, v6); err != nil {
		return err
	}
	return r.wayfinderFillForceChain(nft, table, force, chain)
}

func (r *autoRedirect) wayfinderAddForceMatches(
	nft *nftables.Conn, table *nftables.Table, chain *nftables.Chain, forceName string,
	macs []net.HardwareAddr, v4, v6 []netip.Prefix,
) error {
	if len(macs) == 1 {
		r.wayfinderAddForceRule(nft, table, chain, append(wayfinderForceMACExprs(macs[0]), wayfinderForceGoto(forceName)...))
	} else if len(macs) > 1 {
		macSet := &nftables.Set{
			Table:     table,
			Anonymous: true,
			Constant:  true,
			KeyType:   nftables.TypeEtherAddr,
		}
		elements := make([]nftables.SetElement, 0, len(macs))
		for _, mac := range macs {
			elements = append(elements, nftables.SetElement{Key: []byte(mac)})
		}
		if err := nft.AddSet(macSet, elements); err != nil {
			return err
		}
		exprs := append(wayfinderForceMACLoad(), &expr.Lookup{SourceRegister: 1, SetID: macSet.ID, SetName: macSet.Name})
		r.wayfinderAddForceRule(nft, table, chain, append(exprs, wayfinderForceGoto(forceName)...))
	}
	if err := r.wayfinderAddForcePrefix(nft, table, chain, forceName, v4, nftables.TableFamilyIPv4); err != nil {
		return err
	}
	return r.wayfinderAddForcePrefix(nft, table, chain, forceName, v6, nftables.TableFamilyIPv6)
}

func (r *autoRedirect) wayfinderAddForcePrefix(
	nft *nftables.Conn, table *nftables.Table, chain *nftables.Chain, forceName string,
	prefixes []netip.Prefix, family nftables.TableFamily,
) error {
	if len(prefixes) == 0 {
		return nil
	}
	set, err := nftablesCreateIPSet(nft, table, 0, "", family, nil, prefixes, false, false)
	if err != nil {
		return err
	}
	r.wayfinderAddForceRule(nft, table, chain, append(wayfinderForceSourceExprs(set.ID, set.Name, family), wayfinderForceGoto(forceName)...))
	return nil
}

func (r *autoRedirect) wayfinderAddForceRule(nft *nftables.Conn, table *nftables.Table, chain *nftables.Chain, exprs []expr.Any) {
	nft.AddRule(&nftables.Rule{Table: table, Chain: chain, Exprs: exprs})
}

func wayfinderForceGoto(forceName string) []expr.Any {
	return []expr.Any{
		&expr.Counter{},
		&expr.Verdict{Kind: expr.VerdictGoto, Chain: forceName},
	}
}

func wayfinderForceMACLoad() []expr.Any {
	return []expr.Any{
		&expr.Payload{
			OperationType: expr.PayloadLoad,
			DestRegister:  1,
			Base:          expr.PayloadBaseLLHeader,
			Offset:        6,
			Len:           6,
		},
	}
}

func wayfinderForceMACExprs(mac net.HardwareAddr) []expr.Any {
	return append(wayfinderForceMACLoad(), &expr.Cmp{
		Op:       expr.CmpOpEq,
		Register: 1,
		Data:     []byte(mac),
	})
}

func wayfinderForceSourceExprs(id uint32, name string, family nftables.TableFamily) []expr.Any {
	offset, length := uint32(12), uint32(4)
	if family != nftables.TableFamilyIPv4 {
		offset, length = 8, 16
	}
	return []expr.Any{
		&expr.Meta{Key: expr.MetaKeyNFPROTO, Register: 1},
		&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: []byte{byte(family)}},
		&expr.Payload{
			OperationType: expr.PayloadLoad,
			DestRegister:  1,
			Base:          expr.PayloadBaseNetworkHeader,
			Offset:        offset,
			Len:           length,
		},
		&expr.Lookup{SourceRegister: 1, SetID: id, SetName: name},
	}
}

// wayfinderFillForceChain 往 _force 链里放入「已经决定进入」之后的动作。过滤链(预匹配)不能做重定向,
// 只结束这条链,让后面的 nat 链接手;nat 链重复 DNS 劫持、不可达与 TCP 重定向;prerouting 在标记模式下再打输入标记。
func (r *autoRedirect) wayfinderFillForceChain(nft *nftables.Conn, table *nftables.Table, force, origin *nftables.Chain) error {
	switch {
	case origin.Type == nftables.ChainTypeNAT:
		if err := r.wayfinderForceDNS(nft, table, force, origin); err != nil {
			return err
		}
		r.nftablesCreateUnreachable(nft, table, force)
		if err := r.nftablesCreateRedirect(nft, table, force); err != nil {
			return err
		}
		if origin.Hooknum == nftables.ChainHookPrerouting && r.tunOptions.AutoRedirectMarkMode {
			r.nftablesCreateMark(nft, table, force)
		}
	case origin.Name == "output_udp_icmp":
		r.nftablesCreateUnreachable(nft, table, force)
		r.nftablesCreateMark(nft, table, force)
	default:
		nft.AddRule(&nftables.Rule{
			Table: table,
			Chain: force,
			Exprs: []expr.Any{&expr.Verdict{Kind: expr.VerdictReturn}},
		})
	}
	return nil
}

// wayfinderForceDNS 把 DNS 劫持规则加到 _force 链。判定用原来那条链的钩子(输出链要排除 lo),
// 规则本身写到 _force 链上,这样没有命中的包看不到这些规则。
func (r *autoRedirect) wayfinderForceDNS(nft *nftables.Conn, table *nftables.Table, force, origin *nftables.Chain) error {
	if r.tunOptions.DNSModeOrDefault() != DNSModeHijack {
		return nil
	}
	if origin.Hooknum != nftables.ChainHookPrerouting &&
		!(r.tunOptions.AutoRedirectMarkMode && origin.Hooknum == nftables.ChainHookOutput) {
		return nil
	}
	view := *force
	view.Hooknum = origin.Hooknum
	if r.enableIPv4 {
		if err := r.nftablesCreateDNSHijackRulesForFamily(nft, table, &view, nftables.TableFamilyIPv4, 5, "inet4_local_address_set"); err != nil {
			return err
		}
	}
	if r.enableIPv6 {
		if err := r.nftablesCreateDNSHijackRulesForFamily(nft, table, &view, nftables.TableFamilyIPv6, 6, "inet6_local_address_set"); err != nil {
			return err
		}
	}
	return nil
}
