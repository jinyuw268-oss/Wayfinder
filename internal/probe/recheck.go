package probe

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// globalGroup 内核管理接口合成的全局组,不算「正在使用」某个出口的组。
const globalGroup = "global"

// runRecheck 执行 finish 登记的待复查,结束后撤销登记。
func (s *scheduler) runRecheck(tag string, p params, accept statusSet) {
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		delete(s.rechecks, tag)
		s.mu.Unlock()
	}()
	s.recheck(s.base, tag, p, accept)
}

// recheck 某标签得出 failed / unexpected 后:它正在被某组使用时,RecheckDelaySec 后以 critical 复查一次;
// 复查仍失败才让正在用它的组各自处置。复查出错或复查通过都不采取动作。
func (s *scheduler) recheck(ctx context.Context, tag string, p params, accept statusSet) {
	log := slog.Default()
	clash, err := ports.Lookup[ports.Clash](s.hub)
	if err != nil {
		return
	}
	proxies, err := clash.Proxies(ctx)
	if err != nil {
		log.Debug("recheck skipped: kernel proxies unavailable", "tag", tag, "code", codeOf(err))
		return
	}
	if len(groupsUsing(proxies, tag)) == 0 {
		return
	}
	cfg, _ := s.config()
	if !s.sleep(ctx, secs(cfg.RecheckDelaySec)) {
		return
	}
	res, err := s.await(ctx, jobKey{kind: kindNode, tag: tag, params: p}, accept, tierCritical, false)
	if err != nil || passed(res) {
		return // 复查出错不采取动作;复查通过什么都不做
	}
	// 复查仍失败:按此刻内核里的状态找正在用它的组。
	if proxies, err = clash.Proxies(ctx); err != nil {
		log.Debug("recheck follow-up skipped: kernel proxies unavailable", "tag", tag, "code", codeOf(err))
		return
	}
	users := groupsUsing(proxies, tag)
	if len(users) == 0 {
		return
	}
	doc, err := s.loadDoc(ctx)
	if err != nil {
		log.Debug("recheck follow-up without settings", "tag", tag, "code", codeOf(err))
		doc = nil
	}
	var failovers []string
	for _, name := range users {
		g := groupNamed(doc, name)
		switch {
		case g != nil && g.Type == model.GroupFailover:
			failovers = append(failovers, g.ID)
		case (g != nil && g.Type == model.GroupURLTest) || strings.EqualFold(proxies[name].Type, "URLTest"):
			gp, ga := groupParams(doc, proxies, name, p, accept)
			s.reselect(ctx, name, tag, gp, ga)
		default:
			log.Info("exit failed its recheck; group is selected manually and left as is", "group", name, "tag", tag)
		}
	}
	for _, id := range failovers {
		s.triggerFailover(id)
	}
}

// reselect 以 critical 名额调一次 GroupDelay,让内核重新为该组择优。
func (s *scheduler) reselect(ctx context.Context, group, tag string, p params, accept statusSet) {
	if _, err := s.await(ctx, jobKey{kind: kindGroup, tag: group, params: p}, accept, tierCritical, false); err == nil {
		slog.Default().Info("exit failed its recheck; group asked to reselect", "group", group, "tag", tag)
	}
}

// groupsUsing 正在使用 tag 的组:组的 Now 是 tag,或沿各级组的 Now 一路指到 tag(按名字排序,不含全局组)。
func groupsUsing(proxies map[string]ports.ClashProxy, tag string) []string {
	var out []string
	for name, p := range proxies {
		if name == tag || strings.EqualFold(name, globalGroup) || !isKernelGroup(p) {
			continue
		}
		cur, seen := p.Now, map[string]bool{name: true}
		for cur != "" && cur != tag && !seen[cur] {
			seen[cur] = true
			next, ok := proxies[cur]
			if !ok || !isKernelGroup(next) {
				break
			}
			cur = next.Now
		}
		if cur == tag {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func groupNamed(doc *settings.Document, name string) *model.Group {
	if doc == nil {
		return nil
	}
	for i := range doc.Groups {
		if doc.Groups[i].Name == name {
			return &doc.Groups[i]
		}
	}
	return nil
}

// groupParams 组的有效测速参数:设置里的组按组参数;组内部的子组按包含它的用户组;
// 都找不到时沿用失败那次测速的参数。
func groupParams(doc *settings.Document, proxies map[string]ports.ClashProxy, name string, fallback params, accept statusSet) (params, statusSet) {
	if doc == nil {
		return fallback, accept
	}
	g := groupNamed(doc, name)
	if g == nil {
		g = ownerGroup(doc, proxies, name)
	}
	var gp *model.ProbeParams
	if g != nil {
		gp = &g.Probe
	}
	p := mergeParams(doc.Probe, gp, model.ProbeRequest{})
	a, err := checkParams(p)
	if err != nil {
		return fallback, accept
	}
	return p, a
}

// ownerGroup 找出把内部子组 name 展开在自己名下的用户组(不穿过别的用户组)。
func ownerGroup(doc *settings.Document, proxies map[string]ports.ClashProxy, name string) *model.Group {
	users := map[string]bool{}
	for _, g := range doc.Groups {
		users[g.Name] = true
	}
	var reaches func(from string, visited map[string]bool) bool
	reaches = func(from string, visited map[string]bool) bool {
		for _, m := range proxies[from].All {
			if m == name {
				return true
			}
			if users[m] || visited[m] {
				continue
			}
			if mp, ok := proxies[m]; ok && isKernelGroup(mp) {
				visited[m] = true
				if reaches(m, visited) {
					return true
				}
			}
		}
		return false
	}
	for i := range doc.Groups {
		if reaches(doc.Groups[i].Name, map[string]bool{doc.Groups[i].Name: true}) {
			return &doc.Groups[i]
		}
	}
	return nil
}
