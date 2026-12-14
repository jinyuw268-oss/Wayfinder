package model

import (
	"fmt"
	"net/http"
)

// ErrorCode 统一错误码。HTTP 状态码由错误码唯一决定(见 HTTPStatus)。
type ErrorCode string

const (
	CodeBadRequest         ErrorCode = "bad_request"         // 400 请求参数或请求体不合法;能指出出错字段时 detail 为 FieldDetail
	CodeUnauthorized       ErrorCode = "unauthorized"        // 401 未登录、会话失效或密码错误
	CodeForbidden          ErrorCode = "forbidden"           // 403 缺少客户端标识头、跨站请求等
	CodeNotFound           ErrorCode = "not_found"           // 404 对象不存在
	CodeConflict           ErrorCode = "conflict"            // 409 名称重复、仍被引用、状态不允许等
	CodeConflictingService ErrorCode = "conflicting_service" // 409 检测到其他代理工具在运行,detail 为 ConflictDetail
	CodePayloadTooLarge    ErrorCode = "payload_too_large"   // 413 请求体超过该接口上限
	CodeTooManyRequests    ErrorCode = "too_many_requests"   // 429 节流或锁定中,detail 为 RetryDetail
	CodeInternal           ErrorCode = "internal"            // 500 未预期的内部错误(不带堆栈与凭据)
	CodeNotImplemented     ErrorCode = "not_implemented"     // 501 接口尚未接上实现(桩),detail 为 NotImplementedDetail
	CodeNotSupported       ErrorCode = "not_supported"       // 501 当前内核或环境不具备该能力
	CodeKernelUnreachable  ErrorCode = "kernel_unreachable"  // 502 内核管理接口不可达
	CodeKernelRejected     ErrorCode = "kernel_rejected"     // 502 内核管理接口返回非 2xx,detail 带内核状态码与原文摘要
	CodeUnavailable        ErrorCode = "unavailable"         // 503 依赖的模块未就绪(未接线、内核未运行等)
	CodeTimeout            ErrorCode = "timeout"             // 504 等待内核或外部资源超时
)

// EnumValues 供前端类型生成。
func (ErrorCode) EnumValues() []string {
	return []string{
		string(CodeBadRequest), string(CodeUnauthorized), string(CodeForbidden), string(CodeNotFound),
		string(CodeConflict), string(CodeConflictingService), string(CodePayloadTooLarge),
		string(CodeTooManyRequests), string(CodeInternal), string(CodeNotImplemented),
		string(CodeNotSupported), string(CodeKernelUnreachable), string(CodeKernelRejected),
		string(CodeUnavailable), string(CodeTimeout),
	}
}

// HTTPStatus 返回错误码对应的 HTTP 状态码;未知错误码按 500 处理。
func (c ErrorCode) HTTPStatus() int {
	switch c {
	case CodeBadRequest:
		return http.StatusBadRequest
	case CodeUnauthorized:
		return http.StatusUnauthorized
	case CodeForbidden:
		return http.StatusForbidden
	case CodeNotFound:
		return http.StatusNotFound
	case CodeConflict, CodeConflictingService:
		return http.StatusConflict
	case CodePayloadTooLarge:
		return http.StatusRequestEntityTooLarge
	case CodeTooManyRequests:
		return http.StatusTooManyRequests
	case CodeNotImplemented, CodeNotSupported:
		return http.StatusNotImplemented
	case CodeKernelUnreachable, CodeKernelRejected:
		return http.StatusBadGateway
	case CodeUnavailable:
		return http.StatusServiceUnavailable
	case CodeTimeout:
		return http.StatusGatewayTimeout
	default:
		return http.StatusInternalServerError
	}
}

// Error 统一错误封装:接口响应体为 {"error": {code, message, detail?}}。
// message 是给人看的简短原因(中文),detail 是结构化补充,不得含堆栈、密码、密钥、订阅地址。
type Error struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
	Detail  any       `json:"detail,omitempty"`
}

// ErrorBody 错误响应体。
type ErrorBody struct {
	Error *Error `json:"error"`
}

// NewError 构造统一错误。
func NewError(code ErrorCode, message string) *Error {
	return &Error{Code: code, Message: message}
}

// Errorf 按格式构造统一错误。
func Errorf(code ErrorCode, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// WithDetail 返回带结构化补充的副本。
func (e *Error) WithDetail(detail any) *Error {
	c := *e
	c.Detail = detail
	return &c
}

// Error 实现 error 接口。
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return string(e.Code) + ": " + e.Message
}

// HTTPStatus 返回该错误的 HTTP 状态码。
func (e *Error) HTTPStatus() int {
	return e.Code.HTTPStatus()
}

// FieldDetail bad_request 的 detail:出错字段的 JSON 路径,如 "entries[2].match.domains[0]"。
type FieldDetail struct {
	Field string `json:"field"`
}

// RetryDetail too_many_requests 的 detail:多少秒后可重试。
type RetryDetail struct {
	RetryAfterSec int `json:"retryAfterSec"`
}

// ConflictDetail conflicting_service 的 detail:需要先停用的服务。
type ConflictDetail struct {
	Services []ConflictService `json:"services"`
}

// NotImplementedDetail not_implemented 的 detail:哪个接口还没接上实现。
type NotImplementedDetail struct {
	Endpoint string `json:"endpoint"`
}

// KernelRejectedDetail kernel_rejected 的 detail:内核返回的状态码与原文摘要(截到 300 字)。
type KernelRejectedDetail struct {
	Status int    `json:"status"`
	Body   string `json:"body,omitempty"`
}
