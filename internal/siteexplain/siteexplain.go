package siteexplain

import (
	"context"
	"net/netip"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
)

// Query 是常用网站检测交给分流推算的目标。来源终端保持零值。
// 这个包不登记出厂默认值，探测包和分流包都引用它，两边互不引用。
type Query struct {
	Domain         string
	IP             netip.Addr
	Port           uint16
	Network        string
	SourceIP       netip.Addr
	SourceMAC      string
	SourceHostname string
}

// Choice 是分流推算交回的出口。
type Choice struct {
	Exit    model.ExitRef
	ExitTag string
	Reject  bool
}

// Explain 由分流包在启动时接上。未接上时为 nil。
var Explain func(context.Context, *kconfig.Input, Query) (Choice, error)
