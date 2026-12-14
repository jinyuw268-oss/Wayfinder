//go:build linux

package tun

import (
	"errors"

	"github.com/sagernet/netlink"

	"golang.org/x/sys/unix"
)

// auto_redirect 策略路由的表号固定,装规则之前先清掉上次没收尾留下的(补丁 0220-redirect-table 接进 setupRedirectRoutes)。
//
// 标记模式下 auto_redirect 在优先级 1 加一条 ip rule(from all lookup <表号>,IPv4 / IPv6 各一条),表里给每块开着的网卡
// 各加一条 local 127.0.0.1 / local ::1。上游每次启动随机取表号,正常停止时只删本进程记下的那张表;内核被强行结束
// (kill -9、崩溃)后规则与表留下,下次启动换一个表号,旧的再没人删,每崩溃一次多一组。这里改成:
//
//   - 表号由 tun 的路由表号决定:从它加一开始往后,跳过内核保留的表号(0、252–255)、装着别的路由的表和别的规则指着的表
//     (别的程序在用),取第一张空表或只有重定向路由的表。配置不变,每次得到的就是同一个表号,上次留下的那张表下次照样
//     被选中;
//   - 装新规则之前,两个地址族都查一遍优先级 1 上与 auto_redirect 所加形状相同的规则(from all、查一张表、没有别的条件):
//     查的是这次的表,或者查的表里只有重定向路由(旧版本随机取表号时留下的),就删掉这些规则和那张表里的重定向路由。
//     别的表(空表、装着别的路由的表)上的规则不碰:分不清是不是别人的。
//
// 正常停止的清理照上游。前提与上游相同:一个网络命名空间里只有一个内核在用 auto_redirect(它的 nftables 表名也是固定的)。

// wayfinderRedirectTableReserved:内核保留的表号(未指定、兼容占位、default、main、local),不能当重定向表。
func wayfinderRedirectTableReserved(index uint32) bool {
	return index == unix.RT_TABLE_UNSPEC || index >= unix.RT_TABLE_COMPAT && index <= unix.RT_TABLE_LOCAL
}

// wayfinderPickRedirectTable:从 tun 的路由表号加一往后(到头绕回),第一个 usable 认可的非保留表号。tun 的表号没设时按
// sing-tun 的缺省值算(sing-box 给 tun 用的就是它)。
func wayfinderPickRedirectTable(tunTable int, usable func(index int) bool) int {
	if tunTable <= 0 {
		tunTable = DefaultIPRoute2TableIndex
	}
	for index := uint32(tunTable) + 1; ; index++ {
		if !wayfinderRedirectTableReserved(index) && usable(int(index)) {
			return int(index)
		}
	}
}

// wayfinderRedirectRouteTable 取这次的重定向表号(在 tun 的网络命名空间里调用)。除 auto_redirect 自己那种规则外,别的规则
// 指着的表不取:那张表此刻空着,也可能是别的程序的,它的路由回来之后,优先级 1 的规则会把所有流量带进去。读不出规则时
// 只按表空不空判断,读不出某张表的路由时就用它,与上游随机取号时的做法相同。
func (r *autoRedirect) wayfinderRedirectRouteTable() int {
	referenced := make(map[int]bool)
	rules, err := netlink.RuleList(netlink.FAMILY_ALL)
	if err != nil {
		r.logger.Warn("list rules: ", err)
	}
	for _, rule := range rules {
		if rule.Table > 0 && !wayfinderIsRedirectRule(rule) {
			referenced[rule.Table] = true
		}
	}
	return wayfinderPickRedirectTable(r.tunOptions.IPRoute2TableIndex, func(index int) bool {
		if referenced[index] {
			return false
		}
		routes, err := netlink.RouteListFiltered(netlink.FAMILY_ALL, &netlink.Route{Table: index}, netlink.RT_FILTER_TABLE)
		return err != nil || wayfinderOnlyRedirectRoutes(routes)
	})
}

// wayfinderIsRedirectRoute:auto_redirect 往重定向表里加的那种路由(local 127.0.0.1/32 或 local ::1/128)。
func wayfinderIsRedirectRoute(route netlink.Route) bool {
	_, isRedirectRoute := redirectRouteKeyFromRoute(route)
	return isRedirectRoute && route.Type == unix.RTN_LOCAL
}

// wayfinderOnlyRedirectRoutes:全是重定向路由(一条都没有也算)。
func wayfinderOnlyRedirectRoutes(routes []netlink.Route) bool {
	for _, route := range routes {
		if !wayfinderIsRedirectRoute(route) {
			return false
		}
	}
	return true
}

// wayfinderIsRedirectRule:与 auto_redirect 所加的规则形状相同:优先级 1,查一张非保留的表,没有来源、目的、标记、网卡、
// 协议、端口、用户等任何条件,也不取反、不跳转。
func wayfinderIsRedirectRule(rule netlink.Rule) bool {
	return rule.Priority == redirectRouteRulePriority &&
		rule.Table > 0 && !wayfinderRedirectTableReserved(uint32(rule.Table)) &&
		!rule.Src.IsValid() && !rule.Dst.IsValid() &&
		rule.Mark == 0 && rule.Mask < 0 && rule.Tos == 0 && rule.TunID == 0 && rule.Flow < 0 &&
		rule.IifName == "" && rule.OifName == "" && !rule.Invert && rule.Goto < 0 &&
		rule.IPProto == 0 && rule.Dport == nil && rule.Sport == nil && rule.UIDRange == nil &&
		rule.SuppressPrefixlen < 0 && rule.SuppressIfgroup < 0
}

// wayfinderSweepRedirectRoutesLocked 在装新规则之前清掉上次没收尾留下的重定向规则与路由(见文件头)。在 tun 的网络命名空间
// 里、持有 redirectRouteAccess 时调用,r.redirectRouteTableIndex 已是这次的表号。出错只记日志,不挡启动。
func (r *autoRedirect) wayfinderSweepRedirectRoutesLocked() {
	// 所有地址族一次列出(与上游 tun 收尾时列规则的做法相同),再只看 IPv4 / IPv6 的:单独按 IPv6 列,在没有 IPv6 策略路由的
	// 内核上(启动参数 ipv6.disable=1、没编入 IPv6 多路由表)会报错。
	rules, err := netlink.RuleListFiltered(netlink.FAMILY_ALL, &netlink.Rule{Priority: redirectRouteRulePriority}, netlink.RT_FILTER_PRIORITY)
	if err != nil {
		r.logger.Warn("list redirect rules: ", err)
		return
	}
	type leftover struct{ family, table int }
	var found []leftover
	for _, rule := range rules {
		if (rule.Family == unix.AF_INET || rule.Family == unix.AF_INET6) && wayfinderIsRedirectRule(rule) {
			found = append(found, leftover{rule.Family, rule.Table})
		}
	}
	// 先按删之前的样子认表:同一张表的 IPv4 与 IPv6 规则一起认,不能删完它的路由再去认另一个地址族的规则。
	stale := make(map[int]bool)
	routesOf := make(map[int][]netlink.Route)
	for _, it := range found {
		if _, decided := stale[it.table]; decided {
			continue
		}
		routes, err := netlink.RouteListFiltered(netlink.FAMILY_ALL, &netlink.Route{Table: it.table}, netlink.RT_FILTER_TABLE)
		if err != nil {
			r.logger.Warn("list routes of table ", it.table, ": ", err)
			stale[it.table] = false
			continue
		}
		stale[it.table] = it.table == r.redirectRouteTableIndex || len(routes) > 0 && wayfinderOnlyRedirectRoutes(routes)
		routesOf[it.table] = routes
	}
	for _, it := range found {
		if !stale[it.table] {
			continue
		}
		rule := netlink.NewRule()
		rule.Priority = redirectRouteRulePriority
		rule.Table = it.table
		rule.Family = it.family
		if err := netlink.RuleDel(rule); err != nil && !errors.Is(err, unix.ENOENT) {
			r.logger.Warn("remove redirect rule of table ", it.table, " left behind: ", err)
			continue
		}
		r.logger.Info("removed redirect rule of table ", it.table, " left behind by an earlier run")
	}
	for table, routes := range routesOf {
		if !stale[table] {
			continue
		}
		for index := range routes {
			if !wayfinderIsRedirectRoute(routes[index]) {
				continue
			}
			if err := netlink.RouteDel(&routes[index]); err != nil && !errors.Is(err, unix.ESRCH) && !errors.Is(err, unix.ENOENT) {
				r.logger.Warn("remove redirect route of table ", table, " left behind: ", err)
			}
		}
	}
}
