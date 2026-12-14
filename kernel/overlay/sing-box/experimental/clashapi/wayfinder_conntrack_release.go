package clashapi

import (
	"context"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/wfconntrack"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/log"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/service"
)

// 关闭经 tun 进来的连接时一并删掉它的连接跟踪记录,否则这条连接后面的包仍按旧的 tun 标记进 tun
// (UDP 保活的连接永远会回来)。清理尽力而为,失败不影响关闭连接本身,只记一条警告(与 tun 入站启动时的清理一致)。

// wayfinderConntrackTarget 由 tun 入站实现(protocol/tun 的 WayfinderConntrackTarget)。
type wayfinderConntrackTarget interface {
	WayfinderConntrackTarget() (netns string, inputMark uint32, ok bool)
}

// wayfinderReleaseConnection 在关闭一条连接之前删掉它原方向的连接跟踪记录(补丁 0120 接在 closeConnection 里)。
func wayfinderReleaseConnection(ctx context.Context, metadata adapter.InboundContext) {
	if metadata.InboundType != C.TypeTun {
		return
	}
	inboundManager := service.FromContext[adapter.InboundManager](ctx)
	if inboundManager == nil {
		return
	}
	inbound, loaded := inboundManager.Get(metadata.Inbound)
	if !loaded {
		return
	}
	target, isTarget := inbound.(wayfinderConntrackTarget)
	if !isTarget {
		return
	}
	netns, _, enabled := target.WayfinderConntrackTarget()
	flow, valid := wayfinderConnectionFlow(metadata)
	if enabled && valid {
		if _, err := wfconntrack.ReleaseFlow(netns, flow); err != nil {
			wayfinderConntrackWarn(ctx, "release conntrack entry of the closed connection: ", err)
		}
	}
}

// wayfinderConntrackWarn 用 Clash API 的日志标签记一条清理失败的警告(调用处只有 ctx,日志工厂从 ctx 取)。
func wayfinderConntrackWarn(ctx context.Context, message string, err error) {
	if factory := service.FromContext[log.Factory](ctx); factory != nil {
		factory.NewLogger("clash-api").Warn(message, err)
	}
}

// wayfinderReleaseAllConnections 在关闭全部连接之前删掉各 tun 入站带输入标记的记录
// (补丁 0120 接在 closeAllConnections 里)。
func wayfinderReleaseAllConnections(ctx context.Context) {
	inboundManager := service.FromContext[adapter.InboundManager](ctx)
	if inboundManager == nil {
		return
	}
	for _, inbound := range inboundManager.Inbounds() {
		target, isTarget := inbound.(wayfinderConntrackTarget)
		if !isTarget {
			continue
		}
		if netns, inputMark, enabled := target.WayfinderConntrackTarget(); enabled {
			if _, err := wfconntrack.ReleaseMark(netns, inputMark); err != nil {
				wayfinderConntrackWarn(ctx, "release conntrack entries marked for tun: ", err)
			}
		}
	}
}

// wayfinderConnectionFlow 取连接原方向的五元组。目标优先取 FakeIP 找回域名之前的占位地址,
// 其次取路由改写目标之前的地址,都没有时就是连接的目标地址。
func wayfinderConnectionFlow(metadata adapter.InboundContext) (wfconntrack.Flow, bool) {
	var protocol uint8
	switch metadata.Network {
	case N.NetworkTCP:
		protocol = wfconntrack.ProtocolTCP
	case N.NetworkUDP:
		protocol = wfconntrack.ProtocolUDP
	default:
		return wfconntrack.Flow{}, false
	}
	destination := metadata.Destination
	if metadata.OriginDestination.IsValid() {
		destination = metadata.OriginDestination
	} else if metadata.RouteOriginalDestination.IsValid() {
		destination = metadata.RouteOriginalDestination
	}
	if !metadata.Source.IsIP() || !destination.IsIP() {
		return wfconntrack.Flow{}, false
	}
	return wfconntrack.Flow{
		Protocol:    protocol,
		Source:      metadata.Source.AddrPort(),
		Destination: destination.AddrPort(),
	}, true
}
