package tproxy

import (
	"os"
	"regexp"
	"strconv"

	"wayfinder/internal/model"
)

// auto_redirect 的防火墙标记选位,理由见 doc.go「与 fw4 / mwan3 共存」。
//
// 上游内核按整字写标记(nft `meta mark set <常量>`、`ct mark set meta mark`),按整字比较
// (`meta mark == X`、`ct mark == X`、ip rule `fwmark X` 不带掩码)。所以 input / output / reset 三个标记
// 只能落在其他组件都不用的位上:别人按自己的掩码取位时读到 0,当作没打过标记。

// 放行位:内核声明 pass_mark 能力时写进 tun 入站;按位或写入、按位与判断。
const (
	passMarkBit uint32 = 0x02000000
	passMarkHex        = "0x02000000"
)

// 已知标记用户占用的位。
const (
	mwan3DefaultMask uint32 = 0x00003F00 // mwan3 的 mmx_mask 默认值
	glinetMask       uint32 = 0x0000F000 // GL.iNet
	pbrTailscaleMask uint32 = 0x00FF0000 // PBR、Tailscale
	ctinfoHighMask   uint32 = 0xFC000000 // ctinfo(SQM、qosify)
	ctinfoLowMask    uint32 = 0x01000000 // ctinfo(SQM、qosify)
)

// mwan3ConfigPath mwan3 的 UCI 配置文件;做成变量供测试替换。
var mwan3ConfigPath = "/etc/config/mwan3"

// preferredMarks 上游默认 0x2023 / 0x2024 / 0x2025 去掉落在 mwan3 默认掩码里的 0x2000 位。
var preferredMarks = [3]uint32{0x23, 0x24, 0x25}

// redirectMarks auto_redirect 的三个标记。
type redirectMarks struct {
	Input, Output, Reset uint32
}

// planMarks 读取 mwan3 的 mmx_mask 后选出三个标记。
func planMarks() (redirectMarks, error) {
	return selectMarks(readMwan3Mask())
}

// reservedBits 选标记时要避开的全部位:mmx_mask、其余已知组件的掩码与放行位。
func reservedBits(mwan3Mask uint32) uint32 {
	return mwan3Mask | glinetMask | pbrTailscaleMask | ctinfoHighMask | ctinfoLowMask | passMarkBit
}

// selectMarks 选三个互不相同、非零、与保留位不相交的标记:首选 preferredMarks,
// 不可用时按数值从小到大取空闲位组成的值。空闲位凑不出三个值时报错。
func selectMarks(mwan3Mask uint32) (redirectMarks, error) {
	reserved := reservedBits(mwan3Mask)
	free := ^reserved
	picked := make([]uint32, 0, 3)
	seen := map[uint32]bool{}
	take := func(v uint32) {
		if v != 0 && v&reserved == 0 && !seen[v] {
			seen[v] = true
			picked = append(picked, v)
		}
	}
	for _, v := range preferredMarks {
		take(v)
	}
	// 按数值递增枚举 free 的非空子集。
	for v := uint32(0); len(picked) < 3; {
		v = ((v | reserved) + 1) & free
		if v == 0 {
			return redirectMarks{}, model.Errorf(model.CodeConflict,
				"mwan3 的 mmx_mask（0x%X）与其他组件占满了可用的防火墙标记位，auto_redirect 选不出不冲突的标记；请缩小 mmx_mask 或改用纯 tun", mwan3Mask)
		}
		take(v)
	}
	return redirectMarks{Input: picked[0], Output: picked[1], Reset: picked[2]}, nil
}

// readMwan3Mask 读取 mwan3 配置里的 mmx_mask;文件不存在或没有合法取值时用 mwan3 的默认掩码。
func readMwan3Mask() uint32 {
	data, err := os.ReadFile(mwan3ConfigPath)
	if err != nil {
		return mwan3DefaultMask
	}
	if m, ok := mwan3MaskFromText(string(data)); ok {
		return m
	}
	return mwan3DefaultMask
}

var mmxMaskRE = regexp.MustCompile(`(?m)^\s*option\s+mmx_mask\s+['"]?(0[xX][0-9a-fA-F]+|[0-9]+)['"]?\s*$`)

// mwan3MaskFromText 从 mwan3 的 UCI 文本里取 mmx_mask(十六进制或十进制,可带引号)。
func mwan3MaskFromText(text string) (uint32, bool) {
	m := mmxMaskRE.FindStringSubmatch(text)
	if m == nil {
		return 0, false
	}
	v, err := strconv.ParseUint(m[1], 0, 32)
	if err != nil || v == 0 {
		return 0, false
	}
	return uint32(v), true
}
