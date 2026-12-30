package kernel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/sync/singleflight"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// 内核管理接口客户端的时限与上限。
const (
	clashDialTimeout    = 3 * time.Second
	clashRequestTimeout = 10 * time.Second
	// clashReplySlack 内核自身带时限的请求(测速、DNS 查询)在内核时限之外多等的时间,让内核的失败应答先到。
	clashReplySlack     = 3 * time.Second
	clashReplaceTimeout = 30 * time.Second
	// clashProbeTimeout 能力探测时等内存实时流第一条消息的时间(上游每秒发一条)。
	clashProbeTimeout = 5 * time.Second
	clashMaxBody      = 16 << 20
	clashMaxMessage   = 8 << 20
	// clashExcerptRunes 错误 detail 里内核原文摘要的长度上限(字);clashMessageRunes 错误消息里引用原文的上限。
	clashExcerptRunes = 300
	clashMessageRunes = 120
)

// ClashClient 内核管理接口(Clash API)客户端,实现 ports.Clash,并发安全。
//
// 每次请求都经 endpoint 取当前地址与密钥(内核重启后两者都可能变)。endpoint 返回的错误原样转出,
// 其余错误一律是 *model.Error,且任何错误信息都不含密钥。
type ClashClient struct {
	selectionMu sync.Mutex
	endpoint    func() (ClashEndpoint, error)
	client      *http.Client

	// 时限与上限在构造时取上面的常量,测试里可以调小。
	requestTimeout time.Duration
	replySlack     time.Duration
	replaceTimeout time.Duration
	probeTimeout   time.Duration
	maxBody        int64
	maxMessage     int64

	mu      sync.Mutex
	caps    []model.KernelCapability
	capsSet bool
	// capsGen 每次 SetCapabilities 加一;探测期间被改写过时,探测结果不再记下。
	capsGen uint64
	// capsFlight 合并同一代里同时到达的首次探测,键是调用方读到的 capsGen。
	capsFlight singleflight.Group
}

var _ clashAPI = (*ClashClient)(nil)

// NewClashClient 返回客户端。endpoint 在内核未运行时应返回 *model.Error(unavailable),客户端原样返回该错误。
func NewClashClient(endpoint func() (ClashEndpoint, error)) *ClashClient {
	transport := &http.Transport{
		Proxy:               nil, // 管理接口只在回环上,不经任何系统代理
		DialContext:         (&net.Dialer{Timeout: clashDialTimeout}).DialContext,
		MaxIdleConns:        8,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     30 * time.Second,
	}
	return &ClashClient{
		endpoint: endpoint,
		client: &http.Client{
			Transport: transport,
			// 不跟随重定向:3xx 按非 2xx 报给调用方。
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		requestTimeout: clashRequestTimeout,
		replySlack:     clashReplySlack,
		replaceTimeout: clashReplaceTimeout,
		probeTimeout:   clashProbeTimeout,
		maxBody:        clashMaxBody,
		maxMessage:     clashMaxMessage,
	}
}

// clashRequest 一次 REST 请求。path 是已转义的路径;route 是不含对象名的路由写法,只用于错误信息。
type clashRequest struct {
	method            string
	path              string
	route             string
	query             url.Values
	body              any
	timeout           time.Duration
	productProbeNonce string
}

func clashGet(path string) clashRequest {
	return clashRequest{method: http.MethodGet, path: path, route: path}
}

// clashReply 内核的应答(应答体已读完)。
type clashReply struct {
	status            int
	body              []byte
	productProbeFresh bool
}

// send 发出请求并读完应答体。只在没拿到完整应答(连不上、超时、断开、应答过大)时返回错误,
// 状态码由调用方判断。
func (c *ClashClient) send(ctx context.Context, req clashRequest) (ClashEndpoint, clashReply, error) {
	ep, err := c.endpoint()
	if err != nil {
		return ClashEndpoint{}, clashReply{}, err
	}
	var body io.Reader
	if req.body != nil {
		raw, err := json.Marshal(req.body)
		if err != nil {
			return ep, clashReply{}, model.Errorf(model.CodeInternal, "内核管理接口请求体无法编码（%s）", req.route)
		}
		body = bytes.NewReader(raw)
	}
	timeout := req.timeout
	if timeout <= 0 {
		timeout = c.requestTimeout
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	target := "http://" + ep.Addr + req.path
	if len(req.query) > 0 {
		target += "?" + req.query.Encode()
	}
	hreq, err := http.NewRequestWithContext(rctx, req.method, target, body)
	if err != nil {
		return ep, clashReply{}, model.Errorf(model.CodeInternal, "内核管理接口地址不可用：%s", ep.Addr)
	}
	clashSetBearer(hreq.Header, ep.Secret)
	if req.productProbeNonce != "" {
		hreq.Header.Set(productProbeNonceHeader, req.productProbeNonce)
	}
	if body != nil {
		hreq.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client.Do(hreq)
	if err != nil {
		return ep, clashReply{}, clashTransportError(ctx, rctx, ep, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, c.maxBody+1))
	if err != nil {
		return ep, clashReply{}, clashTransportError(ctx, rctx, ep, err)
	}
	if int64(len(data)) > c.maxBody {
		return ep, clashReply{}, model.Errorf(model.CodeInternal, "内核管理接口应答超过 %s 上限（%s）", clashSizeText(c.maxBody), req.route)
	}
	values := resp.Header.Values(productProbeNonceHeader)
	fresh := req.productProbeNonce != "" && len(values) == 1 && values[0] == req.productProbeNonce
	return ep, clashReply{status: resp.StatusCode, body: data, productProbeFresh: fresh}, nil
}

// call 发请求并要求 2xx;out 非 nil 时把应答体按 JSON 读进 out。
func (c *ClashClient) call(ctx context.Context, req clashRequest, out any) error {
	ep, reply, err := c.send(ctx, req)
	if err != nil {
		return err
	}
	if !clashIs2xx(reply.status) {
		return clashRejected(ep, reply)
	}
	if out != nil && json.Unmarshal(reply.body, out) != nil {
		return clashUnrecognized(req.route)
	}
	return nil
}

// callRaw 要求 2xx 且应答是合法 JSON,原样返回应答体。
func (c *ClashClient) callRaw(ctx context.Context, req clashRequest) (json.RawMessage, error) {
	ep, reply, err := c.send(ctx, req)
	if err != nil {
		return nil, err
	}
	if !clashIs2xx(reply.status) {
		return nil, clashRejected(ep, reply)
	}
	if !json.Valid(reply.body) {
		return nil, clashUnrecognized(req.route)
	}
	return json.RawMessage(reply.body), nil
}

// clashStopped 调用方的 ctx 已结束时给出对应的错误,否则为 nil。取消与到期都按 timeout 报,
// 不报 kernel_unreachable,以免调用方把自己的取消误判为内核故障。
func clashStopped(ctx context.Context) *model.Error {
	switch cause := ctx.Err(); {
	case cause == nil:
		return nil
	case errors.Is(cause, context.DeadlineExceeded):
		return model.NewError(model.CodeTimeout, "等待内核管理接口应答超时")
	default:
		return model.NewError(model.CodeTimeout, "请求已取消")
	}
}

// clashTransportError 把没拿到应答的原因换算成统一错误:超过本次请求的时限 → timeout;
// 连不上、被重置、读到一半断开 → kernel_unreachable。消息带地址,不带密钥。
func clashTransportError(ctx, rctx context.Context, ep ClashEndpoint, err error) *model.Error {
	if e := clashStopped(ctx); e != nil {
		return e
	}
	if errors.Is(rctx.Err(), context.DeadlineExceeded) {
		return model.Errorf(model.CodeTimeout, "等待内核管理接口 %s 应答超时", ep.Addr)
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return model.Errorf(model.CodeKernelUnreachable, "无法连接内核管理接口 %s", ep.Addr)
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return model.Errorf(model.CodeTimeout, "等待内核管理接口 %s 应答超时", ep.Addr)
	}
	return model.Errorf(model.CodeKernelUnreachable, "内核管理接口 %s 连接中断", ep.Addr)
}

// clashRejected 非 2xx 的应答:kernel_rejected,detail 带状态码与内核原文摘要。
func clashRejected(ep ClashEndpoint, reply clashReply) *model.Error {
	excerpt := clashExcerpt(reply.body, ep.Secret)
	detail := model.KernelRejectedDetail{Status: reply.status, Body: excerpt}
	if reply.status == http.StatusUnauthorized {
		return model.NewError(model.CodeKernelRejected, "内核管理接口密钥不匹配").WithDetail(detail)
	}
	msg := fmt.Sprintf("内核管理接口返回 HTTP %d", reply.status)
	if excerpt != "" {
		msg += "：" + clashTruncate(excerpt, clashMessageRunes)
	}
	return model.NewError(model.CodeKernelRejected, msg).WithDetail(detail)
}

// clashUnrecognized 2xx 但应答体不是预期的内容。
func clashUnrecognized(route string) *model.Error {
	return model.Errorf(model.CodeInternal, "内核管理接口应答无法识别（%s）", route)
}

// clashExcerpt 内核原文摘要:应答是带 message 的 JSON 时取 message,否则取原文;抹去密钥后截到 300 字。
func clashExcerpt(body []byte, secret string) string {
	text := string(body)
	var e struct {
		Message *string `json:"message"`
	}
	if json.Unmarshal(body, &e) == nil && e.Message != nil {
		text = *e.Message
	}
	return clashCleanText(text, secret)
}

// clashCleanText 整理内核原文:换掉无效的 UTF-8、去掉首尾空白、抹去密钥,截到 300 字。
func clashCleanText(text, secret string) string {
	text = strings.TrimSpace(strings.ToValidUTF8(text, "\uFFFD"))
	if secret != "" {
		text = strings.ReplaceAll(text, secret, settings.Redacted)
	}
	return clashTruncate(text, clashExcerptRunes)
}

// clashTruncate 超过 n 字时截短,末尾以省略号表示(含省略号共 n 字)。
func clashTruncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

func clashSizeText(n int64) string {
	if n >= 1<<20 && n%(1<<20) == 0 {
		return fmt.Sprintf("%d MiB", n>>20)
	}
	return fmt.Sprintf("%d 字节", n)
}

func clashIs2xx(status int) bool {
	return status >= 200 && status < 300
}

func clashSetBearer(h http.Header, secret string) {
	if secret != "" {
		h.Set("Authorization", "Bearer "+secret)
	}
}

// clashRequireName 名字、id 或域名为空时返回 bad_request,不发请求:空段会让路径落到别的路由上
// (如 DELETE /connections/ 是关闭全部连接),空域名会让上游改去查询根域「.」。
func clashRequireName(what, v string) error {
	if v == "" {
		return model.Errorf(model.CodeBadRequest, "%s不能为空", what)
	}
	return nil
}

// clashNameSegment 把出站或组名放进路径段。上游取出路径参数后还会再做一次 PathUnescape:
// 名字里有 / ; , 时 Go 服务端保留原始路径,路由按原始路径取参数,名字只解码一次;
// 否则路由拿到的已是解码后的路径,名字会被解码两次,这时把 % 再转义一层。
func clashNameSegment(name string) string {
	seg := url.PathEscape(name)
	if !strings.ContainsAny(name, "/;,") {
		seg = strings.ReplaceAll(seg, "%", "%25")
	}
	return seg
}
