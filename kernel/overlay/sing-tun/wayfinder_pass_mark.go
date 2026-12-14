package tun

import (
	"fmt"
	"maps"
	"slices"
)

// 放行位(pass_mark):配置了放行位时,不进 tun 的流量只在包标记与连接标记上按位或上放行位,其余标记位原样保留
// (上游把它们整个换成输出标记,路由器上别的程序用标记做的策略路由就失效了);auto_redirect 的每条链见到包或连接
// 带着放行位就直接放行。放行位不改进 tun 的输入标记、内核自发流量的输出标记与重置标记(这三个标记怎么比较、怎么写入
// 见 wayfinder_mark_mask_linux.go),内核也不为放行位加任何路由规则。

// wayfinderPassMarkConflict 检查放行位与 auto_redirect 自己的标记有没有重叠的位;有重叠时规则无法区分两者。
// 按名字顺序检查:同时和几个标记重叠时,每次报的都是同一个。
func wayfinderPassMarkConflict(passMark uint32, marks map[string]uint32) error {
	if passMark == 0 {
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(marks)) {
		if mark := marks[name]; passMark&mark != 0 {
			return fmt.Errorf("pass mark %#x overlaps %s %#x", passMark, name, mark)
		}
	}
	return nil
}
