package routing

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// maxNameLen 分流条目、终端策略、链式代理名称的长度上限(字符数)。
const maxNameLen = 64

// applyTimeout 后台下发的最长等待;下发本身由 ports.Applier(内核管理模块)合并与排队。
const applyTimeout = 10 * time.Minute

// badField bad_request:消息为「字段:原因」,detail 为 model.FieldDetail(出错字段的 JSON 路径,
// 如 "entries[2].match.domains[0]";dns、tproxy 同一写法)。
func badField(field, format string, args ...any) *model.Error {
	return model.NewError(model.CodeBadRequest, field+":"+fmt.Sprintf(format, args...)).
		WithDetail(model.FieldDetail{Field: field})
}

func loadDoc(ctx context.Context) (*settings.Document, error) {
	st, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return nil, err
	}
	return st.Load(ctx)
}

func updateDoc(ctx context.Context, fn func(doc *settings.Document) error) (*settings.Document, error) {
	st, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return nil, err
	}
	return st.Update(ctx, fn)
}

// applyAsync 保存成功后在后台下发:用一个只带 Hub 的独立 context,请求结束不影响下发;
// 失败只记日志(结果由 Applier 经 apply.done 事件通知前端),Applier 未就绪时记 debug。
func applyAsync(parent context.Context, scope ports.ApplyScope, reason string) {
	ctx := ports.WithHub(context.Background(), ports.HubFrom(parent))
	go func() {
		ctx, cancel := context.WithTimeout(ctx, applyTimeout)
		defer cancel()
		ap, err := ports.Use[ports.Applier](ctx)
		if err != nil {
			slog.Default().Debug("routing: applier not ready, apply skipped", "reason", reason, "err", err)
			return
		}
		if _, err := ap.Apply(ctx, ports.ApplyRequest{Scope: scope, Reason: reason}); err != nil {
			slog.Default().Warn("routing: apply failed", "reason", reason, "err", err)
		}
	}()
}

// newID 生成 12 位十六进制 id,与 taken 报告已占用的 id 不重复。
func newID(taken func(string) bool) string {
	for {
		var b [6]byte
		_, _ = rand.Read(b[:])
		id := hex.EncodeToString(b[:])
		if !taken(id) {
			return id
		}
	}
}

// validID 客户端给出的 id 只能是字母、数字、- 与 _(会出现在接口路径里)。
func validID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func cleanName(field, name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", badField(field, "名称不能为空")
	case utf8.RuneCountInString(name) > maxNameLen:
		return "", badField(field, "名称不能超过 %d 个字符", maxNameLen)
	}
	return name, nil
}

func notFound(what, id string) *model.Error {
	return model.Errorf(model.CodeNotFound, "%s不存在：%s", what, id)
}
