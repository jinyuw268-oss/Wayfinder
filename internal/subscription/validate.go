package subscription

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/http/httpguts"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// defaultImportName 新增内联订阅或本地导入时没给名字用的名字。
const defaultImportName = "本地导入"

// resolveAndValidate 把输入合并进要保存的订阅并校验;URLs / Inline 为 null 时沿用原值。
// 新增时名字可空:远程订阅用第一条链接的主机名,内联订阅用「本地导入」,都与已有订阅名去重;
// 修改时名字不能为空。明确给出的名字与其他订阅重名时 409。
func resolveAndValidate(in model.SubscriptionInput, existing *model.Subscription, doc *settings.Document) (model.Subscription, *model.Error) {
	sub := model.Subscription{
		Source: in.Source, Enabled: in.Enabled, AutoUpdate: in.AutoUpdate, NamePrefix: in.NamePrefix,
		NodeDNS: in.NodeDNS, VerifyTLS: in.VerifyTLS, UserAgent: strings.TrimSpace(in.UserAgent),
		Include: in.Include, Exclude: in.Exclude, DisabledNodes: in.DisabledNodes,
	}
	switch {
	case in.RecognizeRate != nil:
		sub.RecognizeRate = *in.RecognizeRate
	case existing != nil:
		sub.RecognizeRate = existing.RecognizeRate
	default:
		sub.RecognizeRate = true
	}
	switch {
	case in.URLs != nil:
		sub.URLs = splitURLs(*in.URLs)
	case existing != nil:
		sub.URLs = existing.URLs
	}
	switch {
	case in.Inline != nil:
		sub.Inline = *in.Inline
	case existing != nil:
		sub.Inline = existing.Inline
	}

	def := ""
	switch in.Source {
	case model.SourceRemote:
		urls := splitURLs(sub.URLs)
		if len(urls) == 0 {
			return model.Subscription{}, model.NewError(model.CodeBadRequest, "远程订阅至少需要一条 http（s）链接")
		}
		seen := make(map[string]int, len(urls))
		for i, u := range urls {
			if !validSubscriptionURL(u) {
				return model.Subscription{}, model.Errorf(model.CodeBadRequest, "第 %d 条链接格式不正确", i+1)
			}
			if j, dup := seen[u]; dup {
				return model.Subscription{}, model.Errorf(model.CodeBadRequest, "第 %d 条链接与第 %d 条重复", i+1, j+1)
			}
			seen[u] = i
		}
		def = hostOf(urls[0])
	case model.SourceInline:
		if strings.TrimSpace(sub.Inline) == "" {
			return model.Subscription{}, model.NewError(model.CodeBadRequest, "内联订阅内容不能为空")
		}
		def = defaultImportName
	default:
		return model.Subscription{}, model.NewError(model.CodeBadRequest, "订阅来源不合法")
	}

	selfID := ""
	if existing != nil {
		selfID, def = existing.ID, "" // 修改时不补默认名
	}
	name, verr := chooseName(doc, in.Name, selfID, def)
	if verr != nil {
		return model.Subscription{}, verr
	}
	sub.Name = name

	if sub.UserAgent != "" && !httpguts.ValidHeaderFieldValue(sub.UserAgent) {
		return model.Subscription{}, model.NewError(model.CodeBadRequest, "User-Agent 含有不允许的字符")
	}
	if verr := validateAutoUpdate(sub.AutoUpdate); verr != nil {
		return model.Subscription{}, verr
	}
	if sub.Include != "" {
		if _, err := regexp.Compile(sub.Include); err != nil {
			return model.Subscription{}, model.NewError(model.CodeBadRequest, "包含规则不是合法的正则")
		}
	}
	if sub.Exclude != "" {
		if _, err := regexp.Compile(sub.Exclude); err != nil {
			return model.Subscription{}, model.NewError(model.CodeBadRequest, "排除规则不是合法的正则")
		}
	}
	return sub, nil
}

// chooseName 决定订阅名:给了名字(去掉首尾空白后)就用它,与 selfID 以外的订阅重名时 409;新给的名字须过
// checkNameText,修改时沿用原名不再检查(迁移来的旧名字照常能改其他字段)。
// 没给时用 def 并加后缀「 2」「 3」……去重;def 为空表示名字必填。
func chooseName(doc *settings.Document, name, selfID, def string) (string, *model.Error) {
	if n := strings.TrimSpace(name); n != "" {
		if !isOwnName(doc, n, selfID) {
			if verr := checkNameText(n); verr != nil {
				return "", verr
			}
		}
		if nameTaken(doc, n, selfID) {
			return "", model.NewError(model.CodeConflict, "订阅名称重复")
		}
		return n, nil
	}
	if def == "" {
		return "", model.NewError(model.CodeBadRequest, "名称不能为空")
	}
	n := def
	for i := 2; nameTaken(doc, n, selfID); i++ {
		n = def + " " + strconv.Itoa(i)
	}
	return n, nil
}

// maxNameLen 订阅名最多的字符数,与节点组名相同。
const maxNameLen = 64

// checkNameText 新给的订阅名:最多 maxNameLen 个字符,不含控制字符(开了名称前缀时名字会进每个节点的
// 显示名与内核出站标签)。
func checkNameText(name string) *model.Error {
	if utf8.RuneCountInString(name) > maxNameLen {
		return model.Errorf(model.CodeBadRequest, "名称过长（最多 %d 个字符）", maxNameLen)
	}
	if strings.ContainsFunc(name, unicode.IsControl) {
		return model.NewError(model.CodeBadRequest, "名称不能含控制字符")
	}
	return nil
}

// isOwnName 报告 name 是否就是 selfID 这条订阅现在的名字。
func isOwnName(doc *settings.Document, name, selfID string) bool {
	if selfID == "" {
		return false
	}
	i := indexOfSub(doc, selfID)
	return i >= 0 && doc.Subscriptions[i].Name == name
}

func validateAutoUpdate(au model.AutoUpdate) *model.Error {
	if !au.Enabled {
		return nil
	}
	switch au.Mode {
	case model.UpdateDaily:
		if _, _, ok := parseDailyAt(au.At); !ok {
			return model.NewError(model.CodeBadRequest, "每日更新时刻须为 HH:MM")
		}
	case model.UpdateInterval:
		if au.IntervalMin < minIntervalMinutes {
			return model.Errorf(model.CodeBadRequest, "更新间隔不得少于 %d 分钟", minIntervalMinutes)
		}
	default:
		return model.NewError(model.CodeBadRequest, "自动更新方式不合法")
	}
	return nil
}

func nameTaken(doc *settings.Document, name, selfID string) bool {
	for _, s := range doc.Subscriptions {
		if s.ID != selfID && s.Name == name {
			return true
		}
	}
	return false
}

func indexOfSub(doc *settings.Document, id string) int {
	for i, s := range doc.Subscriptions {
		if s.ID == id {
			return i
		}
	}
	return -1
}

func isPermutation(ids []string, subs []model.Subscription) bool {
	if len(ids) != len(subs) {
		return false
	}
	want := make(map[string]bool, len(subs))
	for _, s := range subs {
		want[s.ID] = true
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !want[id] || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// validSubscriptionURL 只接受带主机名的 http / https 链接。
func validSubscriptionURL(u string) bool {
	parsed, err := url.Parse(u)
	if err != nil {
		return false
	}
	return (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Hostname() != ""
}

func hostOf(u string) string {
	parsed, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}

// hostList 链接的主机名(去重,保持顺序),只供识别,不含路径与参数。
func hostList(urls []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, u := range urls {
		if h := hostOf(u); h != "" && !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	return out
}
