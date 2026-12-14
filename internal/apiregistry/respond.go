package apiregistry

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"wayfinder/internal/model"
)

// 接口 JSON 统一用 encoding/json/v2 编解码:nil 切片输出 [] 、nil map 输出 {}(前端类型里列表字段从不为 null);
// 键排序确定;非法 UTF-8 按替换字符输出。字段标签约定:数值 / 布尔 / 时间用 omitzero,字符串 / 切片 / map / 指针用 omitempty。
var marshalOpts = json.JoinOptions(
	json.Deterministic(true),
	jsontext.AllowInvalidUTF8(true),
	jsontext.EscapeForHTML(false),
)

// Marshal 按接口约定编码。实时流消息与 REST 响应都经它。
func Marshal(v any) ([]byte, error) {
	return json.Marshal(v, marshalOpts)
}

// WriteJSON 以 JSON 输出成功响应。
func WriteJSON(w http.ResponseWriter, status int, v any) error {
	body, err := Marshal(v)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, err = w.Write(append(body, '\n'))
	return err
}

// OK 以 200 输出 JSON。
func OK(w http.ResponseWriter, v any) error {
	return WriteJSON(w, http.StatusOK, v)
}

// Created 以 201 输出 JSON。
func Created(w http.ResponseWriter, v any) error {
	return WriteJSON(w, http.StatusCreated, v)
}

// Accepted 以 202 输出 JSON。
func Accepted(w http.ResponseWriter, v any) error {
	return WriteJSON(w, http.StatusAccepted, v)
}

// NoContent 输出 204。
func NoContent(w http.ResponseWriter) error {
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// DecodeJSON 读取请求体到 v:只能是一个 JSON 值、字段名大小写须一致、不得含未知字段、不得超过接口上限
// (httpserver 已限长)。失败返回 bad_request 或 payload_too_large。
func DecodeJSON(r *http.Request, v any) error {
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		return model.NewError(model.CodeBadRequest, "请求体须为 application/json")
	}
	if r.Body == nil || r.Body == http.NoBody {
		return model.NewError(model.CodeBadRequest, "缺少请求体")
	}
	err := json.UnmarshalRead(r.Body, v, json.RejectUnknownMembers(true))
	if err == nil {
		return nil
	}
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		return model.NewError(model.CodePayloadTooLarge, "请求体过大")
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return model.NewError(model.CodeBadRequest, "请求体不完整")
	default:
		return model.Errorf(model.CodeBadRequest, "请求体不合法：%s", shorten(err.Error(), 200))
	}
}

// AsError 把任意错误转成统一错误:*model.Error 原样返回,其余转为 internal(不外露原文)。
func AsError(err error) *model.Error {
	var e *model.Error
	if errors.As(err, &e) {
		return e
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return model.NewError(model.CodePayloadTooLarge, "请求体过大")
	}
	return model.NewError(model.CodeInternal, "内部错误")
}

// WriteError 按统一错误封装输出错误;非 *model.Error 的原文只写日志,不进响应。日志里的路径取 LogPath。
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	e := AsError(err)
	if e.Code == model.CodeInternal {
		slog.Error("request failed", "method", r.Method, "path", LogPath(r), "err", err)
	}
	if e.Code == model.CodeTooManyRequests {
		if d, ok := e.Detail.(model.RetryDetail); ok && d.RetryAfterSec > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(d.RetryAfterSec))
		}
	}
	_ = WriteJSON(w, e.HTTPStatus(), model.ErrorBody{Error: e})
}

// LogPath 日志里记的请求路径。站点根接口(Absolute,如 /share/{token})的路径里带访问令牌:路径等于该接口的模板、
// 或落在模板第一个参数之前的固定前缀之下(如 /share/ 开头)时记清单里的路径模板,不记实际路径;其余原样记 r.URL.Path。
func LogPath(r *http.Request) string {
	p := r.URL.Path
	for _, ep := range catalogue {
		if !ep.Absolute {
			continue
		}
		prefix, _, hasParam := strings.Cut(ep.Path, "{")
		if p == ep.Path || (hasParam && strings.HasPrefix(p, prefix)) {
			return ep.Path
		}
	}
	return p
}

func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
