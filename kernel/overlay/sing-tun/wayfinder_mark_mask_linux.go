//go:build linux

package tun

import (
	"github.com/sagernet/nftables/binaryutil"
	"github.com/sagernet/nftables/expr"
)

// 输出标记与重置标记按掩码判断(补丁 0150-mark-mask 接进各条链与策略路由)。
//
// 上游按整字比较这几个标记(nft 的 `meta mark == X`、`ct mark == X`,ip rule 的 `fwmark X` 不带掩码)。路由器上的
// mwan3 在 mangle OUTPUT 上按自己的掩码(缺省 0x3F00)给内核自己发出的包加位,输出标记 0x24 就成了 0x124:整字比较
// 认不出这是内核自己的流量,TCP 被 nat output 重定向回内核、UDP 被预匹配判进 tun,形成回环。这里改成只看三个标记
// 占用的位(输入 | 输出 | 重置):别的组件按各自掩码加的位不影响判断。前提是三个标记不落在别人的掩码里(面板的选位
// 保证了这一点)。
//
// 写入输出标记的地方(没配放行位时,给不进 tun 的 UDP 与预判放行的首包打标记)也改成只改这些位,别人的位原样保留。
//
// 输入标记不变,仍按整字比较、整字写入:进 tun 的包要整字写成输入标记,不然 mwan3 在更靠前的策略路由(优先级
// 2001 起,tun 的在 9000)里按它自己的位把包带走;而整字写入之后,要按掩码认输入标记,就得把预匹配、
// prerouting_udp_icmp 的两条与放行位改写过的那条一起改,这一版不动。

// wayfinderMarkMaskOf 是三个标记占用的位;没设的按 sing-tun 的缺省值算(与 auto_redirect 用的值一致)。
func wayfinderMarkMaskOf(input, output, reset uint32) uint32 {
	if input == 0 {
		input = DefaultAutoRedirectInputMark
	}
	if output == 0 {
		output = DefaultAutoRedirectOutputMark
	}
	if reset == 0 {
		reset = DefaultAutoRedirectResetMark
	}
	return input | output | reset
}

func (r *autoRedirect) wayfinderMarkMask() uint32 {
	return wayfinderMarkMaskOf(r.tunOptions.AutoRedirectInputMark, r.effectiveOutputMark(), r.effectiveResetMark())
}

// wayfinderMarkMask 给策略路由用(netlink.Rule.Mask 是 int)。
func (t *NativeTun) wayfinderMarkMask() int {
	return int(wayfinderMarkMaskOf(t.options.AutoRedirectInputMark, t.options.AutoRedirectOutputMark, t.options.AutoRedirectResetMark))
}

func (h *nfqueueHandler) wayfinderMarkMask() uint32 {
	return wayfinderMarkMaskOf(h.inputMark, h.outputMark, h.resetMark)
}

// wayfinderMarkMatch:读出标记(load,进 1 号寄存器),与 auto_redirect 自己的标记 mark 比较(op 为相等或不等)。输入
// 标记照上游整字比较;其余只看三个标记占用的位。按位与的结果放进 2 号寄存器,1 号寄存器里留着完整的标记:上游在比较
// 之后接着把 1 号寄存器写进另一个标记(包标记与连接标记互相带上),要带上的是完整的值,别人的位不能丢。
func (r *autoRedirect) wayfinderMarkMatch(load expr.Any, mark uint32, op expr.CmpOp) []expr.Any {
	if mark == r.tunOptions.AutoRedirectInputMark {
		return []expr.Any{load, &expr.Cmp{Op: op, Register: 1, Data: binaryutil.NativeEndian.PutUint32(mark)}}
	}
	return []expr.Any{
		load,
		&expr.Bitwise{
			SourceRegister: 1,
			DestRegister:   2,
			Len:            4,
			Mask:           binaryutil.NativeEndian.PutUint32(r.wayfinderMarkMask()),
			Xor:            binaryutil.NativeEndian.PutUint32(0),
		},
		&expr.Cmp{Op: op, Register: 2, Data: binaryutil.NativeEndian.PutUint32(mark)},
	}
}

// wayfinderSetOutputMarkExprs 是 prerouting_udp_icmp 里给不进 tun 的 UDP / ICMP 打输出标记的写入部分(上游把包标记
// 整个换成输出标记,再把连接标记换成包标记):两个标记都只改三个标记占用的位。配了放行位时整条规则的写入部分由
// wayfinderPassMarkBypassExprs 换成或上放行位。
func (r *autoRedirect) wayfinderSetOutputMarkExprs() []expr.Any {
	exprs := r.wayfinderMarkSet(wayfinderLoadMeta(), wayfinderStoreMeta(), r.tunOptions.AutoRedirectOutputMark)
	exprs = append(exprs, r.wayfinderMarkSet(wayfinderLoadCt(), wayfinderStoreCt(), r.tunOptions.AutoRedirectOutputMark)...)
	return append(exprs, &expr.Counter{})
}

// wayfinderMarkSet:读出标记,三个标记占用的位换成 mark,其余位(别的组件的)原样保留,写回去。
func (r *autoRedirect) wayfinderMarkSet(load, store expr.Any, mark uint32) []expr.Any {
	return []expr.Any{
		load,
		&expr.Bitwise{
			SourceRegister: 1,
			DestRegister:   1,
			Len:            4,
			Mask:           binaryutil.NativeEndian.PutUint32(^r.wayfinderMarkMask()),
			Xor:            binaryutil.NativeEndian.PutUint32(mark),
		},
		store,
	}
}
