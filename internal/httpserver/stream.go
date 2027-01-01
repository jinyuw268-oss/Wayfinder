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
	streamAuthInterval = 500 * time.Millisecond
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
		transport := conn.CloseRead(r.Context())
		err = serveStream(transport, conn, r, ep)
		if transport.Err() != nil {
			return
		}
		if err != nil {
			e := apiregistry.AsError(err)
			// Only the terminal protocol error can be sent after cancellation.
			_ = (&streamWriter{conn: conn}).SendError(transport, e)
			cfg.Logger.Debug("stream ended with error", "endpoint", ep.ID, "code", e.Code)
			_ = conn.Close(websocket.StatusCode(4000+e.HTTPStatus()), string(e.Code))
			return
		}
		_ = conn.Close(websocket.StatusNormalClosure, "")
	})
}

func serveStream(transport context.Context, conn *websocket.Conn, r *http.Request, ep apiregistry.Endpoint) error {
	check, err := prepareStream(r, ep)
	if err != nil {
		return err
	}
	fn, ok := apiregistry.StreamFor(ep.ID)
	if !ok {
		return notImplemented(ep)
	}
	ctx, cancel := context.WithCancelCause(transport)
	defer cancel(nil)
	if check != nil {
		go watchStreamSession(ctx, cancel, check)
	}
	go keepAlive(ctx, conn)
	sw := &streamWriter{conn: conn, check: check}
	err = fn(ctx, sw, r.WithContext(ctx))
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	if check != nil {
		if invalid := check(); invalid != nil {
			return invalid
		}
	}
	return err
}

type streamAuthenticator interface {
	PrepareStreamSession(*http.Request) (func() error, error)
}

func prepareStream(r *http.Request, ep apiregistry.Endpoint) (func() error, error) {
	if ep.Access != apiregistry.Protected {
		return nil, nil
	}
	a := apiregistry.CurrentAuthenticator()
	if a == nil {
		return nil, model.NewError(model.CodeUnavailable, "鉴权模块未就绪")
	}
	if binder, ok := a.(streamAuthenticator); ok {
		check, err := binder.PrepareStreamSession(r)
		if check == nil && err == nil {
			return nil, model.NewError(model.CodeUnavailable, "无法确认登录状态")
		}
		return check, err
	}
	// Authenticator implementations without a session handle recheck the
	// original handshake, never a request modified by the stream handler.
	req := r.Clone(r.Context())
	check := func() error { return a.Authenticate(req) }
	return check, check()
}

func watchStreamSession(ctx context.Context, cancel context.CancelCauseFunc, check func() error) {
	tick := time.NewTicker(streamAuthInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := check(); err != nil {
				cancel(err)
				return
			}
		}
	}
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
	mu    sync.Mutex
	conn  *websocket.Conn
	check func() error
}

func (s *streamWriter) write(ctx context.Context, msg model.StreamMessage) error {
	body, err := apiregistry.Marshal(msg)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.check != nil {
		if err := s.check(); err != nil {
			return err
		}
	}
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
