package httpserver

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
)

const (
	streamWriteTimeout = 10 * time.Second
	streamPingInterval = 30 * time.Second
)

// streamHandler 实时流。握手先完成(同源校验由 websocket.Accept 负责,跨站握手直接拒绝),
// 之后再鉴权与查实现:失败时发一条 error 消息说明原因,并以 4000+HTTP 状态码关闭
// (如 4401 未登录、4501 未实现、4503 未就绪),前端据此区分「重新登录」与「稍后重连」。
func streamHandler(cfg Config, ep apiregistry.Endpoint) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return // Accept 已写出握手失败的响应
		}
		defer conn.CloseNow()
		conn.SetReadLimit(4096)
		ctx := conn.CloseRead(r.Context())
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		sw := &streamWriter{conn: conn}

		if fail := streamPrecheck(r, ep); fail != nil {
			_ = sw.SendError(ctx, fail)
			_ = conn.Close(websocket.StatusCode(4000+fail.HTTPStatus()), string(fail.Code))
			return
		}
		fn, _ := apiregistry.StreamFor(ep.ID)
		go keepAlive(ctx, conn)
		if err := fn(ctx, sw, r); err != nil && ctx.Err() == nil {
			e := apiregistry.AsError(err)
			_ = sw.SendError(ctx, e)
			cfg.Logger.Debug("stream ended with error", "endpoint", ep.ID, "err", err)
			_ = conn.Close(websocket.StatusCode(4000+e.HTTPStatus()), string(e.Code))
			return
		}
		_ = conn.Close(websocket.StatusNormalClosure, "")
	})
}

func streamPrecheck(r *http.Request, ep apiregistry.Endpoint) *model.Error {
	if ep.Access == apiregistry.Protected {
		a := apiregistry.CurrentAuthenticator()
		if a == nil {
			return model.NewError(model.CodeUnavailable, "鉴权模块未就绪")
		}
		if err := a.Authenticate(r); err != nil {
			return apiregistry.AsError(err)
		}
	}
	if _, ok := apiregistry.StreamFor(ep.ID); !ok {
		return notImplemented(ep)
	}
	return nil
}

func keepAlive(ctx context.Context, conn *websocket.Conn) {
	t := time.NewTicker(streamPingInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pctx, cancel := context.WithTimeout(ctx, streamWriteTimeout)
			err := conn.Ping(pctx)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

type streamWriter struct {
	mu   sync.Mutex
	conn *websocket.Conn
}

func (s *streamWriter) write(ctx context.Context, msg model.StreamMessage) error {
	body, err := apiregistry.Marshal(msg)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, streamWriteTimeout)
	defer cancel()
	return s.conn.Write(wctx, websocket.MessageText, body)
}

func (s *streamWriter) Send(ctx context.Context, data any) error {
	return s.write(ctx, model.StreamMessage{Type: model.StreamData, Data: data})
}

func (s *streamWriter) SendError(ctx context.Context, err error) error {
	return s.write(ctx, model.StreamMessage{Type: model.StreamError, Error: apiregistry.AsError(err)})
}
