package sharelink

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
	"wayfinder/internal/subscription/format"
)

// errShareGone 令牌找不到、分享停用或已过期时一律回它,不让取用方分辨是哪一种。
var errShareGone = model.NewError(model.CodeNotFound, "分享链接无效或已失效")

// contentTypes 各输出格式的 Content-Type。
var contentTypes = map[model.ShareFormat]string{
	model.ShareURIList: "text/plain; charset=utf-8",
	model.ShareClash:   "text/yaml; charset=utf-8",
	model.ShareSingBox: "application/json",
}

// 按 User-Agent 推定输出格式的关键字(比较时不分大小写)。
var (
	clashAgents   = []string{"clash", "mihomo", "stash", "verge", "flclash"}
	singBoxAgents = []string{"sing-box", "sfa", "sfi", "sfm", "sft"}
)

// fetch 取用订阅分享。错误照常交给统一错误输出(它对站点根接口在日志里记接口模板 /share/{token},令牌不进日志);
// panic 由 recoverFetch 收尾。
func (s *service) fetch(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	var linkID string // 找到分享后填上,panic 时记进日志
	defer recoverFetch(w, &linkID)
	return s.serveShare(w, r, &linkID)
}

// recoverFetch 接住取用途中的 panic,回 500「内部错误」;日志只记接口模板路径与分享 id,不记 panic 原文
// (写出的是节点配置,原文可能带出节点凭据;httpserver 通用的恢复会记原文)。
// http.ErrAbortHandler 是有意中止连接,照原样再 panic。
func recoverFetch(w http.ResponseWriter, linkID *string) {
	v := recover()
	if v == nil {
		return
	}
	if v == http.ErrAbortHandler {
		panic(v)
	}
	slog.Error("share link: panic while serving", "path", shareRoute, "link", *linkID)
	e := model.NewError(model.CodeInternal, "内部错误")
	_ = apiregistry.WriteJSON(w, e.HTTPStatus(), model.ErrorBody{Error: e})
}

func (s *service) serveShare(w http.ResponseWriter, r *http.Request, linkID *string) error {
	now := s.now()
	if ok, wait := s.throttle.allow(clientIP(r), now); !ok {
		return model.NewError(model.CodeTooManyRequests, "取用过于频繁，请稍后再试").
			WithDetail(model.RetryDetail{RetryAfterSec: retrySeconds(wait)})
	}
	f, err := pickFormat(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	store, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return err
	}
	doc, err := store.Load(ctx)
	if err != nil {
		return err
	}
	link, ok := lookupToken(doc.ShareLinks, r.PathValue("token"))
	if !ok || !link.Enabled || expired(link, now) {
		return errShareGone
	}
	*linkID = link.ID
	defs, err := currentNodes(ctx)
	if err != nil {
		return err
	}
	body, err := render(ctx, f, link, selectNodes(defs, link.Selection))
	if err != nil {
		return err
	}
	h := w.Header()
	h.Set("Content-Type", contentTypes[f])
	h.Set("Content-Disposition", "attachment; filename*=UTF-8''"+extValue(link.Name))
	h.Set("Profile-Update-Interval", "24")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	if r.Method == http.MethodGet {
		s.stats.record(link.ID, now)
	}
	return nil
}

// render 把选出的节点读回并按格式写出。读不回的节点跳过并记日志;写出失败返回普通错误,
// 统一错误输出据此回 500「内部错误」,原文只进日志。
func render(ctx context.Context, f model.ShareFormat, link model.ShareLink, defs []ports.NodeDefinition) ([]byte, error) {
	fctx := format.Context(ctx)
	nodes := make([]format.Named, 0, len(defs))
	for _, d := range defs {
		e, err := fromOutbound(fctx, d.Outbound, d.Endpoint)
		if err != nil {
			slog.Warn("share link: node skipped", "link", link.ID, "node", d.Node.ID, "err", err)
			continue
		}
		nodes = append(nodes, format.Named{Name: d.Node.Name, Entry: e})
	}
	var (
		body []byte
		err  error
	)
	switch f {
	case model.ShareClash:
		body, _, err = writeClash(nodes, link.Name)
	case model.ShareSingBox:
		body, _, err = writeSingBox(fctx, nodes)
	default:
		body, _ = writeURIList(nodes)
	}
	if err != nil {
		return nil, fmt.Errorf("share link %s: writing %s: %w", link.ID, f, err)
	}
	return body, nil
}

// pickFormat 取 ?format=(须与 model.ShareFormat 的取值完全一致,否则 400);没给时按 User-Agent 推定。
func pickFormat(r *http.Request) (model.ShareFormat, error) {
	v := r.URL.Query().Get("format")
	if v == "" {
		return formatForAgent(r.UserAgent()), nil
	}
	if !slices.Contains(model.ShareFormat("").EnumValues(), v) {
		return "", model.NewError(model.CodeBadRequest, "format 取值须为 uri、clash 或 singbox")
	}
	return model.ShareFormat(v), nil
}

// formatForAgent Clash 系客户端给 clash,内核自家的客户端给 singbox,其余给节点链接列表。
func formatForAgent(ua string) model.ShareFormat {
	ua = strings.ToLower(ua)
	switch {
	case containsAny(ua, clashAgents):
		return model.ShareClash
	case containsAny(ua, singBoxAgents):
		return model.ShareSingBox
	}
	return model.ShareURIList
}

func containsAny(s string, words []string) bool {
	return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(s, w) })
}

// lookupToken 按令牌找分享:长度不对直接不匹配;否则逐条比较 SHA-256 摘要(常量时间),不提前退出。
func lookupToken(links []model.ShareLink, token string) (model.ShareLink, bool) {
	if len(token) != tokenLen {
		return model.ShareLink{}, false
	}
	want := sha256.Sum256([]byte(token))
	var (
		found model.ShareLink
		hit   bool
	)
	for _, l := range links {
		got := sha256.Sum256([]byte(l.Token))
		if subtle.ConstantTimeCompare(want[:], got[:]) == 1 {
			found, hit = l, true
		}
	}
	return found, hit
}

// extValue 按 RFC 8187 写出 filename* 的值部分:attr-char 原样,其余字节按 UTF-8 百分号编码。
func extValue(s string) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("!#$&+-.^_`|~", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexDigits[c>>4])
		b.WriteByte(hexDigits[c&0x0f])
	}
	return b.String()
}
