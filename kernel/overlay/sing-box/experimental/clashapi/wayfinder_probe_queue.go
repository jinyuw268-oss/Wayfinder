// probe_queue 的内核管理接口部分:单节点与组测速经内核实例共用的测速协调器(补丁 0021 接入),
// 以及 GET /wayfinder/probes 公布排队状态。
//
// 参数:priority=critical|interactive|background(单节点缺省 interactive;组测速 force=true 缺省 interactive,否则
// background);单节点 since=<毫秒时间戳>,有比它新的结果就直接用、不再测。组测速的 timeout 是每个成员自己的超时
// (从拿到名额起算),请求在全部成员测完后返回;urltest 组的应答头 X-Wayfinder-Group-Check 为 started(本次发起这一轮)
// 或 joined(加入了正在进行的一轮)。

package clashapi

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/urltest"
	"github.com/sagernet/sing-box/protocol/group"
	"github.com/sagernet/sing/common"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/render"
)

const wayfinderGroupCheckHeader = "X-Wayfinder-Group-Check"

func init() {
	registerWayfinderCapability("probe_queue")
	registerWayfinderRoutes(func(server *Server, r chi.Router) {
		r.Get("/probes", func(w http.ResponseWriter, r *http.Request) {
			render.JSON(w, r, wayfinderProbeQueue(server).Status())
		})
	})
}

// wayfinderProbeQueue 本内核实例的测速协调器(以内核实例的上下文建立,不随某个请求结束)。
func wayfinderProbeQueue(server *Server) *urltest.ProbeQueue {
	return urltest.WayfinderManagerQueue(server.ctx, server.urlTestHistory, server.outbound)
}

// wayfinderProbeProxy 测一个出站(按其当前选中的节点 realTag 记录)。probed 为 false 表示直接用了比 since 新的结果。
func wayfinderProbeProxy(server *Server, w http.ResponseWriter, r *http.Request, proxy adapter.Outbound, realTag, link string, expected urltest.StatusSet, timeout time.Duration) (urltest.ProbeResult, bool) {
	if timeout <= 0 {
		return urltest.ProbeResult{Err: context.DeadlineExceeded, TimedOut: true}, false
	}
	query := r.URL.Query()
	queue := wayfinderProbeQueue(server)
	if since, err := strconv.ParseInt(query.Get("since"), 10, 64); err == nil && since > 0 {
		if cached, found := queue.Lookup(realTag, link, expected, since); found {
			return cached, false
		}
	}
	priority := urltest.ParseProbePriority(query.Get("priority"), urltest.ProbeInteractive)
	nonce := wayfinderProductProbeNonce(r.Header.Values(wayfinderProductProbeNonceHeader), proxy, realTag)
	result := queue.Submit(r.Context(), priority, urltest.ProbeTarget{
		Tag:      realTag,
		Link:     link,
		Expected: expected,
		Timeout:  timeout,
		Dial: func(ctx context.Context) urltest.ProbeResult {
			result := urltest.ProbeOutbound(ctx, proxy, link, expected)
			result.ProductCaptureNonce = nonce
			return result
		},
	})
	if result.Err == nil && nonce != "" && nonce == result.ProductCaptureNonce {
		w.Header().Set(wayfinderProductProbeNonceHeader, nonce)
	}
	return result, true
}

// wayfinderProbeGroup 测一个组的全部成员。urltest 组跑(或加入)它自己的一轮,用它自己的地址与可接受状态码;
// 其余组按请求给的地址与可接受状态码测其成员。
func wayfinderProbeGroup(server *Server, w http.ResponseWriter, r *http.Request, outboundGroup adapter.OutboundGroup, link string, expected urltest.StatusSet, memberTimeout time.Duration) (map[string]uint16, error) {
	query := r.URL.Query()
	priority := urltest.ProbeBackground
	if query.Get("force") == "true" {
		priority = urltest.ProbeInteractive
	}
	priority = urltest.ParseProbePriority(query.Get("priority"), priority)
	if urlTestGroup, isURLTest := outboundGroup.(*group.URLTest); isURLTest {
		result, started, err := urlTestGroup.URLTestRound(r.Context(), priority, memberTimeout)
		if err != nil {
			return nil, err
		}
		if started {
			w.Header().Set(wayfinderGroupCheckHeader, "started")
		} else {
			w.Header().Set(wayfinderGroupCheckHeader, "joined")
		}
		return result, nil
	}
	members := common.FilterNotNil(common.Map(outboundGroup.All(), func(tag string) adapter.Outbound {
		member, _ := server.outbound.Outbound(tag)
		return member
	}))
	return group.URLTestOutboundsWith(r.Context(), wayfinderProbeQueue(server), server.outbound, server.logger,
		members, link, expected, 0, true, priority, memberTimeout), nil
}

// wayfinderRenderProbeFailure 测速失败的应答:超时 504、其余 503,message 与上游相同,另带原始报错 error,
// 收到 HTTP 应答时再带状态码 status。
func wayfinderRenderProbeFailure(w http.ResponseWriter, r *http.Request, result urltest.ProbeResult) {
	body := render.M{"message": "An error occurred in the delay test", "error": result.Err.Error()}
	status := http.StatusServiceUnavailable
	if result.TimedOut {
		body["message"] = ErrRequestTimeout.Message
		status = http.StatusGatewayTimeout
	}
	if result.Status != 0 {
		body["status"] = result.Status
	}
	render.Status(r, status)
	render.JSON(w, r, body)
}
