package kernel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

const (
	// clashDefaultDelayMs DelayParams.TimeoutMs 为 0 时的测速超时。
	clashDefaultDelayMs = 5000
	// clashMaxDelayMs 上游按 16 位有符号整数读取测速超时。
	clashMaxDelayMs = 32767
	// clashMsgMemberMissing GroupDelay 里内核没有给出延迟的成员。
	clashMsgMemberMissing = "内核未返回该成员的延迟"
	// clashProbeStartGap 带 probe_queue 的内核两次起测之间的最小间隔(内核侧见 kernel/overlay/sing-box/common/urltest/
	// wayfinder_probe_queue.go 的 wayfinderDefaultMinInterval),估算组测速的排队时间用。
	clashProbeStartGap = 250 * time.Millisecond
)

// Version 内核版本串,原样返回,如 "wayfinder-kernel 1.14.1-wayfinder.4"(上游内核是 "sing-box 1.14.1")。
func (c *ClashClient) Version(ctx context.Context) (string, error) {
	var out struct {
		Version string `json:"version"`
	}
	if err := c.call(ctx, clashGet("/version"), &out); err != nil {
		return "", err
	}
	if out.Version == "" {
		return "", clashUnrecognized("/version")
	}
	return out.Version, nil
}

// Proxies 全部出站、endpoint 与组,含内核合成的 GLOBAL。
func (c *ClashClient) Proxies(ctx context.Context) (map[string]ports.ClashProxy, error) {
	var out struct {
		Proxies map[string]ports.ClashProxy `json:"proxies"`
	}
	if err := c.call(ctx, clashGet("/proxies"), &out); err != nil {
		return nil, err
	}
	if out.Proxies == nil {
		return nil, clashUnrecognized("/proxies")
	}
	return out.Proxies, nil
}

// Select 在 selector 组里选择成员。组不存在(404)、不是 selector 或成员不存在(400)都按 kernel_rejected 返回。
func (c *ClashClient) Select(ctx context.Context, group, member string) error {
	c.selectionMu.Lock()
	defer c.selectionMu.Unlock()
	return c.selectLocked(ctx, group, member)
}

// ProductSelect serializes against ordinary panel selection. A mismatching
// prior value or generation must not overwrite the operator's later edit.
func (c *ClashClient) ProductSelect(ctx context.Context, group, prior, member string, current func(context.Context) bool) error {
	c.selectionMu.Lock()
	defer c.selectionMu.Unlock()
	if current == nil || !current(ctx) {
		return context.Canceled
	}
	proxies, err := c.Proxies(ctx)
	if err != nil || proxies[group].Now != prior || !slices.Contains(proxies[group].All, prior) ||
		!slices.Contains(proxies[group].All, member) || !current(ctx) {
		return context.Canceled
	}
	if e := c.selectLocked(ctx, group, member); e != nil {
		return e
	}
	proxies, err = c.Proxies(ctx)
	if err != nil || proxies[group].Now != member || !current(ctx) {
		return context.Canceled
	}
	return nil
}

func (c *ClashClient) selectLocked(ctx context.Context, group, member string) error {
	if err := clashRequireName("组名", group); err != nil {
		return err
	}
	if err := clashRequireName("成员名", member); err != nil {
		return err
	}
	return c.call(ctx, clashRequest{
		method: http.MethodPut,
		path:   "/proxies/" + clashNameSegment(group),
		route:  "/proxies/{name}",
		body:   map[string]string{"name": member},
	}, nil)
}

const productProbeNonceHeader = "X-Wayfinder-Product-Probe-Nonce"

// NodeDelay 测一个出站。503 / 504 是对象本身测速失败或超时,结果 OK 为 false、error 为 nil;
// 其余非 2xx(含对象不存在的 404)返回 kernel_rejected。
func (c *ClashClient) NodeDelay(ctx context.Context, name string, p ports.DelayParams) (ports.DelayResult, error) {
	if err := clashRequireName("出站名", name); err != nil {
		return ports.DelayResult{}, err
	}
	query, per, err := c.delayQuery(ctx, p)
	if err != nil {
		return ports.DelayResult{}, err
	}
	req := clashRequest{
		method:  http.MethodGet,
		path:    "/proxies/" + clashNameSegment(name) + "/delay",
		route:   "/proxies/{name}/delay",
		query:   query,
		timeout: per + c.replySlack,
	}
	if p.ProveFreshProductRoute {
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err == nil {
			req.productProbeNonce = hex.EncodeToString(nonce[:])
		}
	}
	ep, reply, err := c.send(ctx, req)
	if err != nil {
		return ports.DelayResult{}, err
	}
	var body struct {
		Delay  *int `json:"delay"`
		Status *int `json:"status"`
	}
	decoded := json.Unmarshal(reply.body, &body) == nil
	var res ports.DelayResult
	if decoded && body.Status != nil {
		res.StatusCode = *body.Status
	}
	switch {
	case clashIs2xx(reply.status):
		if !decoded || body.Delay == nil {
			return ports.DelayResult{}, clashUnrecognized(req.route)
		}
		res.OK, res.DelayMs = true, *body.Delay
		res.ProductRouteFresh = reply.productProbeFresh
	case clashDelayFailed(reply.status):
		res.Error = clashFailureText(ep, reply)
	default:
		return ports.DelayResult{}, clashRejected(ep, reply)
	}
	return res, nil
}

// GroupDelay 测一个组的全部成员:先取组的成员表,再请内核测速(请求时限见 groupDelayTimeout);内核应答里缺的成员
// 记为失败。返回的键正好是组的成员。
func (c *ClashClient) GroupDelay(ctx context.Context, group string, p ports.DelayParams) (map[string]ports.DelayResult, error) {
	if err := clashRequireName("组名", group); err != nil {
		return nil, err
	}
	query, per, err := c.delayQuery(ctx, p)
	if err != nil {
		return nil, err
	}
	seg := clashNameSegment(group)
	var info ports.ClashProxy
	if err := c.call(ctx, clashRequest{method: http.MethodGet, path: "/proxies/" + seg, route: "/proxies/{name}"}, &info); err != nil {
		return nil, err
	}
	req := clashRequest{
		method:  http.MethodGet,
		path:    "/group/" + seg + "/delay",
		route:   "/group/{name}/delay",
		query:   query,
		timeout: c.groupDelayTimeout(ctx, group, info.All, per),
	}
	ep, reply, err := c.send(ctx, req)
	if err != nil {
		return nil, err
	}
	out := make(map[string]ports.DelayResult, len(info.All))
	switch {
	case clashIs2xx(reply.status):
		var delays map[string]int
		if json.Unmarshal(reply.body, &delays) != nil {
			return nil, clashUnrecognized(req.route)
		}
		for _, m := range info.All {
			if d, ok := delays[m]; ok {
				out[m] = ports.DelayResult{OK: true, DelayMs: d}
			} else {
				out[m] = ports.DelayResult{Error: clashMsgMemberMissing}
			}
		}
	case clashDelayFailed(reply.status):
		text := clashFailureText(ep, reply)
		for _, m := range info.All {
			out[m] = ports.DelayResult{Error: text}
		}
	default:
		return nil, clashRejected(ep, reply)
	}
	return out, nil
}

// delayQuery 把测速参数换算成查询串,并给出内核的测速超时(请求时限由调用方在它之上加余量)。
// http:// 地址在内核没有 http_probe 能力时报 not_supported(上游会静默换成默认地址);
// 可接受状态码只在内核有 expected_status 能力时下发,排队优先级只在内核有 probe_queue 能力时下发,否则忽略。
func (c *ClashClient) delayQuery(ctx context.Context, p ports.DelayParams) (url.Values, time.Duration, error) {
	ms := p.TimeoutMs
	if ms == 0 {
		ms = clashDefaultDelayMs
	}
	if ms < 0 || ms > clashMaxDelayMs {
		return nil, 0, model.Errorf(model.CodeBadRequest, "测速超时须在 1–%d 毫秒之间", clashMaxDelayMs)
	}
	q := url.Values{"timeout": {strconv.Itoa(ms)}}
	if p.URL != "" {
		// 与上游的判断一致(区分大小写的前缀):只有它会被内核换成默认地址。
		if strings.HasPrefix(p.URL, "http://") {
			if err := c.require(ctx, model.CapHTTPProbe, "当前内核不支持 http:// 测速地址（内核会改用默认地址）"); err != nil {
				return nil, 0, err
			}
		}
		q.Set("url", p.URL)
	}
	if p.AcceptStatus != "" {
		ok, err := c.has(ctx, model.CapExpectedStatus)
		if err != nil {
			return nil, 0, err
		}
		if ok {
			q.Set("expected", p.AcceptStatus)
		}
	}
	// 排队优先级:取值与内核的 priority 参数相同(critical / interactive / background);没有 probe_queue 能力的
	// 内核不认这个参数,不带。
	if p.Priority != "" {
		ok, err := c.has(ctx, model.CapProbeQueue)
		if err != nil {
			return nil, 0, err
		}
		if ok {
			q.Set("priority", string(p.Priority))
		}
	}
	return q, time.Duration(ms) * time.Millisecond, nil
}

// groupDelayTimeout 组测速请求的时限,per 为内核的测速超时。上游内核把它当整组的时限,多等 replySlack 即可。
// 有 probe_queue 能力的内核把它当每个成员自己的超时(从拿到名额起算),成员经内核共用的测速队列排队、全部测完才回应:
// 要测的出站数取组里的(嵌套的组逐层展开,见 clashGroupLeaves;读不到全部出站时取直接成员数)加上队列里正在测与排着的,
// 按后台档可用的并发(limit - 1,至少 1;读不到队列状态时按 1)分成若干轮,每轮一个测速超时加上这一轮的起测间隔,
// 最后再多等 replySlack。请求带 critical / interactive 优先级时内核能用满 limit、还能越过低档排队的,
// 按后台档估算只会偏长。能力取不到时按上游内核算。
func (c *ClashClient) groupDelayTimeout(ctx context.Context, group string, members []string, per time.Duration) time.Duration {
	if ok, err := c.has(ctx, model.CapProbeQueue); err != nil || !ok {
		return per + c.replySlack
	}
	n := len(members)
	if all, err := c.Proxies(ctx); err == nil {
		n = clashGroupLeaves(all, group)
	}
	slots := 1
	if raw, err := c.ProbeQueue(ctx); err == nil {
		var st struct {
			Limit   int `json:"limit"`
			Running int `json:"running"`
			Queued  int `json:"queued"`
		}
		if json.Unmarshal(raw, &st) == nil {
			n += max(st.Running, 0) + max(st.Queued, 0)
			slots = max(st.Limit-1, 1)
		}
	}
	rounds := max((n+slots-1)/slots, 1)
	return time.Duration(rounds)*(per+time.Duration(slots)*clashProbeStartGap) + c.replySlack
}

// clashGroupLeaves 组 root 要测的出站数:成员逐层展开(成员表非空的算组,每个组只展开一次),出站按出现的次数计
// (嵌套的 urltest 组用自己的测速地址另测一轮,同一个出站可能测两次)。
func clashGroupLeaves(all map[string]ports.ClashProxy, root string) int {
	expanded := map[string]bool{}
	var count func(group string) int
	count = func(group string) int {
		if expanded[group] {
			return 0
		}
		expanded[group] = true
		n := 0
		for _, m := range all[group].All {
			if len(all[m].All) > 0 {
				n += count(m)
			} else {
				n++
			}
		}
		return n
	}
	return count(root)
}

// clashDelayFailed 测速接口的 503 / 504:对象本身测速失败或超时,不是接口错误。
func clashDelayFailed(status int) bool {
	return status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

// clashFailureText 测速失败的原因。扩展内核的失败应答在 error 里另给原始报错,message 是上游原句(失败时是固定的
// "An error occurred in the delay test",超时是 "Timeout"):有 error 就用它,超时(504)时前面带上 message;
// 没有 error 时(上游内核、组测速出错)取 message 或原文。
func clashFailureText(ep ClashEndpoint, reply clashReply) string {
	var e struct {
		Message string  `json:"message"`
		Error   *string `json:"error"`
	}
	if json.Unmarshal(reply.body, &e) == nil && e.Error != nil {
		if cause := clashCleanText(*e.Error, ep.Secret); cause != "" {
			if msg := strings.TrimSpace(e.Message); reply.status == http.StatusGatewayTimeout && msg != "" && msg != cause {
				return clashCleanText(msg+": "+cause, ep.Secret)
			}
			return cause
		}
	}
	if s := clashExcerpt(reply.body, ep.Secret); s != "" {
		return s
	}
	return fmt.Sprintf("测速失败（HTTP %d）", reply.status)
}

// Connections 连接表快照。
func (c *ClashClient) Connections(ctx context.Context) (ports.ClashConnections, error) {
	var out ports.ClashConnections
	if err := c.call(ctx, clashGet("/connections"), &out); err != nil {
		return ports.ClashConnections{}, err
	}
	return out, nil
}

// CloseConnection 关闭一条连接(内核对不存在的 id 也回 204)。
func (c *ClashClient) CloseConnection(ctx context.Context, id string) error {
	if err := clashRequireName("连接 id", id); err != nil {
		return err
	}
	return c.call(ctx, clashRequest{method: http.MethodDelete, path: "/connections/" + url.PathEscape(id), route: "/connections/{id}"}, nil)
}

// CloseAllConnections 关闭全部连接。
func (c *ClashClient) CloseAllConnections(ctx context.Context) error {
	return c.call(ctx, clashRequest{method: http.MethodDelete, path: "/connections", route: "/connections"}, nil)
}

// FlushFakeIP 清空 FakeIP 缓存。
func (c *ClashClient) FlushFakeIP(ctx context.Context) error {
	return c.call(ctx, clashRequest{method: http.MethodPost, path: "/cache/fakeip/flush", route: "/cache/fakeip/flush"}, nil)
}

// DNSQuery 经内核 DNS 路由查询,返回内核原文;qtype 缺省 "A",name 为空时回 bad_request、不发请求。
// 内核自身的 DNS 查询时限与普通请求时限相同,这里多等一点,让内核的失败应答先到。
func (c *ClashClient) DNSQuery(ctx context.Context, name, qtype string) (json.RawMessage, error) {
	if err := clashRequireName("域名", name); err != nil {
		return nil, err
	}
	if qtype == "" {
		qtype = "A"
	}
	return c.callRaw(ctx, clashRequest{
		method:  http.MethodGet,
		path:    "/dns/query",
		route:   "/dns/query",
		query:   url.Values{"name": {name}, "type": {qtype}},
		timeout: c.requestTimeout + c.replySlack,
	})
}

// ReplaceOutbounds 运行中替换出站(PUT /wayfinder/outbounds),需要 hot_replace_outbounds 能力。
func (c *ClashClient) ReplaceOutbounds(ctx context.Context, req ports.OutboundReplace) (ports.OutboundReplaceResult, error) {
	if err := c.require(ctx, model.CapHotReplaceOutbounds, "当前内核不支持运行中替换出站"); err != nil {
		return ports.OutboundReplaceResult{}, err
	}
	var out ports.OutboundReplaceResult
	err := c.call(ctx, clashRequest{
		method:  http.MethodPut,
		path:    "/wayfinder/outbounds",
		route:   "/wayfinder/outbounds",
		body:    req,
		timeout: c.replaceTimeout,
	}, &out)
	if err != nil {
		return ports.OutboundReplaceResult{}, err
	}
	return out, nil
}

// ProbeQueue 内核测速排队状态原文(GET /wayfinder/probes),需要 probe_queue 能力。
func (c *ClashClient) ProbeQueue(ctx context.Context) (json.RawMessage, error) {
	if err := c.require(ctx, model.CapProbeQueue, "当前内核不支持读取测速排队状态"); err != nil {
		return nil, err
	}
	return c.callRaw(ctx, clashGet("/wayfinder/probes"))
}
