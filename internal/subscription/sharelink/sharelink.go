package sharelink

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
	"wayfinder/internal/subscription/format"
)

// 读回与写出由 format 包实现;放在函数变量后面,单测可以换成假实现。
var (
	fromOutbound = format.FromOutbound
	writeURIList = format.WriteURIList
	writeClash   = format.WriteClash
	writeSingBox = format.WriteSingBox
)

// tokenBytes 令牌的随机字节数;tokenLen 是它的 base64url(无填充)长度。
const tokenBytes = 32

var tokenLen = base64.RawURLEncoding.EncodedLen(tokenBytes)

// service 订阅分享的进程内状态:时钟、访问统计与取用节流。接口处理与模块共用 current 指向的这一份。
type service struct {
	now      func() time.Time
	stats    *statsStore
	throttle *throttle
}

func newService(now func() time.Time) *service {
	return &service{now: now, stats: newStatsStore(), throttle: newThrottle()}
}

var current atomic.Pointer[service]

func init() {
	current.Store(newService(time.Now))
	handle(apiregistry.EpShareLinksList, (*service).list)
	handle(apiregistry.EpShareLinksCreate, (*service).create)
	handle(apiregistry.EpShareLinksUpdate, (*service).update)
	handle(apiregistry.EpShareLinksDelete, (*service).remove)
	handle(apiregistry.EpShareFetch, (*service).fetch)
	ports.RegisterModule(ports.Module{Name: "sharelink", Order: ports.OrderShare, Start: startModule, Stop: stopModule})
}

func handle(id apiregistry.EndpointID, fn func(*service, http.ResponseWriter, *http.Request) error) {
	apiregistry.Handle(id, func(w http.ResponseWriter, r *http.Request) error { return fn(current.Load(), w, r) })
}

// shareRoute 取用接口的路径模板(/share/{token}),取自接口清单。
var shareRoute = func() string {
	ep, _ := apiregistry.EndpointByID(apiregistry.EpShareFetch)
	return ep.FullPath()
}()

// sharePath 分享地址的路径部分。令牌只含 base64url 字符,不需要再转义。
func sharePath(token string) string {
	return strings.Replace(shareRoute, "{token}", token, 1)
}

var errLinkNotFound = model.NewError(model.CodeNotFound, "订阅分享不存在")

func (s *service) list(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	store, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return err
	}
	defs, err := currentNodes(ctx)
	if err != nil {
		return err
	}
	doc, err := store.Load(ctx)
	if err != nil {
		return err
	}
	links := doc.ShareLinks
	slices.SortStableFunc(links, func(a, b model.ShareLink) int { return a.CreatedAt.Compare(b.CreatedAt) })
	now := s.now()
	out := make([]model.ShareLinkView, 0, len(links))
	for _, l := range links {
		out = append(out, s.view(l, defs, now))
	}
	return apiregistry.OK(w, out)
}

func (s *service) create(w http.ResponseWriter, r *http.Request) error {
	var in model.ShareLinkInput
	if err := apiregistry.DecodeJSON(r, &in); err != nil {
		return err
	}
	name, sel, err := checkInput(in)
	if err != nil {
		return err
	}
	if err := checkName(name); err != nil {
		return err
	}
	ctx := r.Context()
	store, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return err
	}
	defs, err := currentNodes(ctx)
	if err != nil {
		return err
	}
	var link model.ShareLink
	if _, err := store.Update(ctx, func(doc *settings.Document) error {
		if err := nameConflict(doc.ShareLinks, name, ""); err != nil {
			return err
		}
		link = model.ShareLink{
			ID:        newLinkID(doc.ShareLinks),
			Name:      name,
			Enabled:   in.Enabled,
			Selection: sel,
			ExpireAt:  utc(in.ExpireAt),
			Token:     newToken(),
			CreatedAt: s.now().UTC(),
		}
		doc.ShareLinks = append(doc.ShareLinks, link)
		return nil
	}); err != nil {
		return err
	}
	return apiregistry.Created(w, s.view(link, defs, s.now()))
}

func (s *service) update(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	var in model.ShareLinkInput
	if err := apiregistry.DecodeJSON(r, &in); err != nil {
		return err
	}
	name, sel, err := checkInput(in)
	if err != nil {
		return err
	}
	ctx := r.Context()
	store, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return err
	}
	defs, err := currentNodes(ctx)
	if err != nil {
		return err
	}
	var link model.ShareLink
	if _, err := store.Update(ctx, func(doc *settings.Document) error {
		i := slices.IndexFunc(doc.ShareLinks, func(l model.ShareLink) bool { return l.ID == id })
		if i < 0 {
			return errLinkNotFound
		}
		if name != doc.ShareLinks[i].Name { // 沿用原名不再检查,恢复的备份里的旧名字照常能改其他字段
			if err := checkName(name); err != nil {
				return err
			}
		}
		if err := nameConflict(doc.ShareLinks, name, id); err != nil {
			return err
		}
		l := &doc.ShareLinks[i]
		l.Name, l.Enabled, l.Selection, l.ExpireAt = name, in.Enabled, sel, utc(in.ExpireAt)
		if in.RotateToken {
			l.Token = newToken()
		}
		link = *l
		return nil
	}); err != nil {
		return err
	}
	return apiregistry.OK(w, s.view(link, defs, s.now()))
}

func (s *service) remove(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	ctx := r.Context()
	store, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return err
	}
	if _, err := store.Update(ctx, func(doc *settings.Document) error {
		i := slices.IndexFunc(doc.ShareLinks, func(l model.ShareLink) bool { return l.ID == id })
		if i < 0 {
			return errLinkNotFound
		}
		doc.ShareLinks = slices.Delete(doc.ShareLinks, i, i+1)
		return nil
	}); err != nil {
		return err
	}
	s.stats.remove(id) // 随下一次定时落盘(或模块停止时)从统计文件里消失
	return apiregistry.NoContent(w)
}

// view 组装接口视图:令牌只出现在 Path 里。
func (s *service) view(l model.ShareLink, defs []ports.NodeDefinition, now time.Time) model.ShareLinkView {
	v := model.ShareLinkView{
		ID:        l.ID,
		Name:      l.Name,
		Enabled:   l.Enabled,
		Selection: l.Selection,
		ExpireAt:  l.ExpireAt,
		CreatedAt: l.CreatedAt,
		Path:      sharePath(l.Token),
		NodeCount: len(selectNodes(defs, l.Selection)),
		Expired:   expired(l, now),
	}
	if st, ok := s.stats.get(l.ID); ok {
		at := st.LastAt
		v.AccessCount, v.LastAccessAt = st.Count, &at
	}
	return v
}

// checkInput 规整并校验请求体:名字去空白后非空;Selection.All 为假时订阅与节点至少选一项。
func checkInput(in model.ShareLinkInput) (string, model.ShareSelection, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return "", model.ShareSelection{}, model.NewError(model.CodeBadRequest, "名称不能为空")
	}
	sel := model.ShareSelection{
		All:             in.Selection.All,
		SubscriptionIDs: cleanIDs(in.Selection.SubscriptionIDs),
		NodeIDs:         cleanIDs(in.Selection.NodeIDs),
	}
	if !sel.All && len(sel.SubscriptionIDs) == 0 && len(sel.NodeIDs) == 0 {
		return "", model.ShareSelection{}, model.NewError(model.CodeBadRequest, "请选择分享范围：全部节点，或至少一个订阅或节点")
	}
	return name, sel, nil
}

// maxNameLen 分享名最多的字符数,与订阅名、节点组名相同。
const maxNameLen = 64

// checkName 新给的分享名:最多 maxNameLen 个字符,不含控制字符。
func checkName(name string) error {
	if utf8.RuneCountInString(name) > maxNameLen {
		return model.Errorf(model.CodeBadRequest, "名称过长（最多 %d 个字符）", maxNameLen)
	}
	if strings.ContainsFunc(name, unicode.IsControl) {
		return model.NewError(model.CodeBadRequest, "名称不能含控制字符")
	}
	return nil
}

// cleanIDs 去掉空白与重复的 id,保持原顺序;一个都不剩时返回 nil。
func cleanIDs(ids []string) []string {
	var out []string
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// nameConflict 名字与 self 以外的分享重名时返回 409。
func nameConflict(links []model.ShareLink, name, self string) error {
	for _, l := range links {
		if l.ID != self && l.Name == name {
			return model.Errorf(model.CodeConflict, "名称「%s」已被其他订阅分享使用", name)
		}
	}
	return nil
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func newLinkID(existing []model.ShareLink) string {
	for {
		id := "l-" + hex.EncodeToString(randomBytes(8))
		if !slices.ContainsFunc(existing, func(l model.ShareLink) bool { return l.ID == id }) {
			return id
		}
	}
}

// newToken 32 字节随机数的 base64url(无填充)。
func newToken() string {
	return base64.RawURLEncoding.EncodeToString(randomBytes(tokenBytes))
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b) // crypto/rand.Read 不返回错误:取不到随机数时直接终止进程
	return b
}

// currentNodes 取当前节点;节点来源未接线时如实报 unavailable,不编造节点数。
func currentNodes(ctx context.Context) ([]ports.NodeDefinition, error) {
	src, err := ports.Use[ports.NodeSource](ctx)
	if err != nil {
		return nil, err
	}
	return src.Nodes(ctx)
}

// selectNodes 按分享范围选节点:All 为真时全部,否则所列订阅的节点并上所列节点;按节点 id 去重,保持 defs 的顺序。
func selectNodes(defs []ports.NodeDefinition, sel model.ShareSelection) []ports.NodeDefinition {
	subs := toSet(sel.SubscriptionIDs)
	ids := toSet(sel.NodeIDs)
	seen := make(map[string]bool, len(defs))
	out := make([]ports.NodeDefinition, 0, len(defs))
	for _, d := range defs {
		if !sel.All && !subs[d.Node.SubscriptionID] && !ids[d.Node.ID] {
			continue
		}
		if seen[d.Node.ID] {
			continue
		}
		seen[d.Node.ID] = true
		out = append(out, d)
	}
	return out
}

func toSet(xs []string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

// expired 到了 ExpireAt 那一刻即算过期。
func expired(l model.ShareLink, now time.Time) bool {
	return l.ExpireAt != nil && !now.Before(*l.ExpireAt)
}
