//go:build linux

package tun

import (
	"github.com/sagernet/nftables"
	"github.com/sagernet/nftables/binaryutil"
	"github.com/sagernet/nftables/expr"

	"github.com/florianl/go-nfqueue/v2"
)

// 下面是放行位用到的 nft 表达式片段,由补丁 0100-pass-mark-rules 接进各条链。没配放行位时一条也不加,
// 规则与上游完全相同。

// wayfinderCheckPassMark 在建立 auto_redirect 之前检查放行位(补丁接在 NewAutoRedirect 里)。
func (r *autoRedirect) wayfinderCheckPassMark() error {
	return wayfinderPassMarkConflict(r.tunOptions.PassMark, map[string]uint32{
		"auto redirect input mark":  r.tunOptions.AutoRedirectInputMark,
		"auto redirect output mark": r.effectiveOutputMark(),
		"auto redirect reset mark":  r.effectiveResetMark(),
	})
}

// wayfinderPassMarkExclude 在一条链的最前面加两条:包标记或连接标记带放行位就直接 return。
func (r *autoRedirect) wayfinderPassMarkExclude(nft *nftables.Conn, table *nftables.Table, chain *nftables.Chain) {
	for _, exprs := range wayfinderPassMarkExcludeRules(r.tunOptions.PassMark) {
		nft.AddRule(&nftables.Rule{Table: table, Chain: chain, Exprs: exprs})
	}
}

// wayfinderPassMarkPreMatch 给预匹配链加「互相带上」两条(放在判断回包方向那条之后)。
func (r *autoRedirect) wayfinderPassMarkPreMatch(nft *nftables.Conn, table *nftables.Table, chain *nftables.Chain) {
	for _, exprs := range wayfinderPassMarkPreMatchRules(r.tunOptions.PassMark) {
		nft.AddRule(&nftables.Rule{Table: table, Chain: chain, Exprs: exprs})
	}
}

// wayfinderPassMarkExcludeRules:包标记带放行位就 return;连接标记带放行位就 return。
func wayfinderPassMarkExcludeRules(passMark uint32) [][]expr.Any {
	if passMark == 0 {
		return nil
	}
	var rules [][]expr.Any
	for _, load := range []expr.Any{wayfinderLoadMeta(), wayfinderLoadCt()} {
		rules = append(rules, append(wayfinderHasPassMark(load, passMark),
			&expr.Counter{},
			&expr.Verdict{Kind: expr.VerdictReturn},
		))
	}
	return rules
}

// wayfinderPassMarkPreMatchRules:包带放行位(预判放行后 NF_REPEAT 回来的首包)就给连接或上放行位;连接带放行位
// (这条连接的后续包)就给包或上放行位。两条都 return,带放行位的包不再送进 nfqueue。
func wayfinderPassMarkPreMatchRules(passMark uint32) [][]expr.Any {
	if passMark == 0 {
		return nil
	}
	return [][]expr.Any{
		wayfinderCarryPassMark(wayfinderLoadMeta(), wayfinderLoadCt(), wayfinderStoreCt(), passMark),
		wayfinderCarryPassMark(wayfinderLoadCt(), wayfinderLoadMeta(), wayfinderStoreMeta(), passMark),
	}
}

// wayfinderCarryPassMark:from 带放行位时给另一边(toLoad / toStore)或上放行位,然后 return。
func wayfinderCarryPassMark(from, toLoad, toStore expr.Any, passMark uint32) []expr.Any {
	exprs := wayfinderHasPassMark(from, passMark)
	exprs = append(exprs, wayfinderOrPassMark(toLoad, toStore, passMark)...)
	return append(exprs, &expr.Counter{}, &expr.Verdict{Kind: expr.VerdictReturn})
}

// wayfinderPassMarkBypassExprs 改写 prerouting_udp_icmp 里给不进 tun 的 UDP / ICMP 打标记的那条规则:上游把包标记
// 与连接标记都换成输出标记;配了放行位时保留它的匹配部分(连接标记不是输入标记),改成两者各自或上放行位。
func (r *autoRedirect) wayfinderPassMarkBypassExprs(upstream []expr.Any) []expr.Any {
	passMark := r.tunOptions.PassMark
	if passMark == 0 {
		return upstream
	}
	exprs := append([]expr.Any{}, upstream[:2]...)
	exprs = append(exprs, wayfinderOrPassMark(wayfinderLoadMeta(), wayfinderStoreMeta(), passMark)...)
	exprs = append(exprs, wayfinderOrPassMark(wayfinderLoadCt(), wayfinderStoreCt(), passMark)...)
	return append(exprs, &expr.Counter{})
}

// wayfinderBypassMark 是预判放行时 nfqueue 判决带回的标记:配了放行位时为包原来的标记或上放行位;没配时上游整个换成
// 输出标记,这里只把三个标记占用的位换成输出标记,别的组件的位保留(见 wayfinder_mark_mask_linux.go)。
func (h *nfqueueHandler) wayfinderBypassMark(attr nfqueue.Attribute) uint32 {
	var mark uint32
	if attr.Mark != nil {
		mark = *attr.Mark
	}
	if h.passMark == 0 {
		return mark&^h.wayfinderMarkMask() | h.outputMark
	}
	return mark | h.passMark
}

func wayfinderLoadMeta() expr.Any {
	return &expr.Meta{Key: expr.MetaKeyMARK, Register: 1}
}

func wayfinderStoreMeta() expr.Any {
	return &expr.Meta{Key: expr.MetaKeyMARK, Register: 1, SourceRegister: true}
}

func wayfinderLoadCt() expr.Any {
	return &expr.Ct{Key: expr.CtKeyMARK, Register: 1}
}

func wayfinderStoreCt() expr.Any {
	return &expr.Ct{Key: expr.CtKeyMARK, Register: 1, SourceRegister: true}
}

// wayfinderHasPassMark:读出标记,只留放行位,不为 0 才往下走。
func wayfinderHasPassMark(load expr.Any, passMark uint32) []expr.Any {
	return []expr.Any{
		load,
		&expr.Bitwise{
			SourceRegister: 1,
			DestRegister:   1,
			Len:            4,
			Mask:           binaryutil.NativeEndian.PutUint32(passMark),
			Xor:            binaryutil.NativeEndian.PutUint32(0),
		},
		&expr.Cmp{Op: expr.CmpOpNeq, Register: 1, Data: binaryutil.NativeEndian.PutUint32(0)},
	}
}

// wayfinderOrPassMark:读出标记,按位或上放行位(与 ^放行位 再异或放行位),写回去;其余位不动。
func wayfinderOrPassMark(load, store expr.Any, passMark uint32) []expr.Any {
	return []expr.Any{
		load,
		&expr.Bitwise{
			SourceRegister: 1,
			DestRegister:   1,
			Len:            4,
			Mask:           binaryutil.NativeEndian.PutUint32(^passMark),
			Xor:            binaryutil.NativeEndian.PutUint32(passMark),
		},
		store,
	}
}
