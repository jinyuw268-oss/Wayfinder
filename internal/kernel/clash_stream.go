package kernel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"

	"github.com/coder/websocket"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

var clashStreamKinds = []ports.StreamKind{ports.StreamTraffic, ports.StreamMemory, ports.StreamLogs, ports.StreamConnections}

// Stream 经 WebSocket 订阅内核实时流(ws://<地址>/<kind>?<query>),每条文本消息复制后交给 fn。
// 鉴权走 Authorization 头,密钥不进地址。ctx 取消时关闭连接并返回 nil;fn 返回错误时关闭连接并返回该错误;
// 连接断开返回 kernel_unreachable;握手被拒(如 401)返回 kernel_rejected。
//
// 上游的实时流处理从不读取客户端发来的帧,关闭握手只会等到库的超时,所以结束时直接断开连接。
func (c *ClashClient) Stream(ctx context.Context, kind ports.StreamKind, query url.Values, fn func(raw json.RawMessage) error) error {
	if !slices.Contains(clashStreamKinds, kind) {
		return model.Errorf(model.CodeBadRequest, "未知的内核实时流：%s", kind)
	}
	ep, err := c.endpoint()
	if err != nil {
		return err
	}
	conn, err := c.dialStream(ctx, ep, kind, query)
	if err != nil || conn == nil {
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(c.maxMessage)

	var buf bytes.Buffer
	for {
		typ, r, err := conn.Reader(ctx)
		if err == nil {
			buf.Reset()
			_, err = buf.ReadFrom(r)
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return clashStreamLost(ep, kind, err, c.maxMessage)
		}
		if typ != websocket.MessageText {
			continue
		}
		if err := fn(bytes.Clone(buf.Bytes())); err != nil {
			return err
		}
	}
}

// dialStream 完成握手。ctx 在握手期间被取消时返回 (nil, nil)。
func (c *ClashClient) dialStream(ctx context.Context, ep ClashEndpoint, kind ports.StreamKind, query url.Values) (*websocket.Conn, error) {
	target := "ws://" + ep.Addr + "/" + string(kind)
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	header := http.Header{}
	clashSetBearer(header, ep.Secret)
	dctx, cancel := context.WithTimeout(ctx, c.requestTimeout)
	defer cancel() // 握手完成后连接已交给调用方,不再受 dctx 约束
	conn, resp, err := websocket.Dial(dctx, target, &websocket.DialOptions{HTTPClient: c.client, HTTPHeader: header})
	if err == nil {
		return conn, nil
	}
	if ctx.Err() != nil {
		return nil, nil
	}
	if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
		var body []byte
		if resp.Body != nil {
			body, _ = io.ReadAll(resp.Body) // 库已把握手失败的应答体截到 1 KiB
		}
		return nil, clashRejected(ep, clashReply{status: resp.StatusCode, body: body})
	}
	return nil, clashTransportError(ctx, dctx, ep, err)
}

// clashStreamLost 实时流读取失败:一律按 kernel_unreachable 报,调用方负责重连与退避。
func clashStreamLost(ep ClashEndpoint, kind ports.StreamKind, err error, limit int64) *model.Error {
	switch {
	case errors.Is(err, websocket.ErrMessageTooBig):
		return model.Errorf(model.CodeKernelUnreachable, "内核实时流 %s 的单条消息超过 %s 上限，连接已关闭", kind, clashSizeText(limit))
	case websocket.CloseStatus(err) != -1:
		return model.Errorf(model.CodeKernelUnreachable, "内核关闭了实时流 %s（%s，关闭码 %d）", kind, ep.Addr, websocket.CloseStatus(err))
	default:
		return model.Errorf(model.CodeKernelUnreachable, "内核实时流 %s 连接断开（%s）", kind, ep.Addr)
	}
}
