package migrate

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// 条目状态。
const (
	statusMigrated = "migrated"
	statusSkipped  = "skipped"
	// statusRemoved 目标里原有、因迁移被删除的对象(只在加 --force 时发生;conflict 时表示将被删除)。
	statusRemoved = "removed"
)

// Item 一条迁移结果。Reason 对已迁移的条目是补充说明,对未迁移的条目是原因,对删除的条目是删除原因;
// 都不含敏感值。
type Item struct {
	// Section 对应的新设置部分;旧数据里没有对应部分的条目为空串。
	Section string `json:"section"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	// Manual 未迁移、需要在新面板里手动处理的条目(如引用的规则集面板的来源里没有);Status 为 skipped。
	Manual bool `json:"manual,omitempty"`

	// bucket 人看的输出里把同类条目合成一行时用的标题,如「界面偏好」;short 是合并时列出的短名。
	bucket, short string
}

// plan 从旧数据换算出的迁移内容。apply 把它写进设置文档。
type plan struct {
	items []Item

	// subs 迁移的订阅(含手动节点组成的内联订阅);groups、entries 引用的组 id 是临时 id,apply 时换成最终 id。
	subs    []model.Subscription
	groups  []model.Group
	entries []model.RoutingEntry
	// groupItem 临时组 id → 该组在 items 里的序号;entryItem 同理。apply 改名时补充说明。
	groupItem map[string]int
	entryItem map[string]int
	// ruleSetManual 因规则集按面板默认来源核对而需要手动处理的条目序号;目标设置用自定义来源时 apply 补充说明。
	ruleSetManual []int
	fallback      *model.ExitRef
	// setters 单项设置(开关、地址、参数),各自只改一个字段。
	setters []func(doc *settings.Document)
}

func (p *plan) add(section settings.Section, status, name, reason string) int {
	p.items = append(p.items, Item{Section: string(section), Name: name, Status: status, Reason: reason})
	return len(p.items) - 1
}

func (p *plan) migrated(section settings.Section, name, note string) int {
	return p.add(section, statusMigrated, name, note)
}

func (p *plan) skipped(section settings.Section, name, reason string) int {
	return p.add(section, statusSkipped, name, reason)
}

// manual 记一条未迁移、需要在新面板里手动处理的条目。
func (p *plan) manual(section settings.Section, name, reason string) int {
	i := p.skipped(section, name, reason)
	p.items[i].Manual = true
	return i
}

// set 记下一项单项设置及其条目。
func (p *plan) set(section settings.Section, name, note string, fn func(doc *settings.Document)) {
	p.migrated(section, name, note)
	p.setters = append(p.setters, fn)
}

func (p *plan) counts() (migrated, skipped, removed int) {
	for _, it := range p.items {
		switch it.Status {
		case statusMigrated:
			migrated++
		case statusRemoved:
			removed++
		default:
			skipped++
		}
	}
	return
}

// manualCount 需要手动处理的条目数(都计在 skipped 里)。
func (p *plan) manualCount() int {
	n := 0
	for _, it := range p.items {
		if it.Manual {
			n++
		}
	}
	return n
}

// note 给已有条目补一句说明。
func (p *plan) note(i int, s string) {
	if p.items[i].Reason == "" {
		p.items[i].Reason = s
	} else {
		p.items[i].Reason += "；" + s
	}
}

// joinNotes 把几句说明连成一句,跳过空串。
func joinNotes(notes ...string) string {
	var out []string
	for _, n := range notes {
		if n != "" {
			out = append(out, n)
		}
	}
	return strings.Join(out, "；")
}

// quoted 「名字」。
func quoted(s string) string { return "「" + s + "」" }

// listNames 把名字连成「a、b、c」,超过 limit 个时只列前 limit 个并注明总数。
func listNames(names []string, limit int) string {
	if len(names) <= limit {
		return strings.Join(names, "、")
	}
	return fmt.Sprintf("%s 等 %d 项", strings.Join(names[:limit], "、"), len(names))
}

// hostOf 只取网址的主机名(不含用户名、端口、路径与参数);认不出时返回空串。
func hostOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// httpURL 报告 raw 是否为带主机名的 http / https 网址。
func httpURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

var safeIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// idAllocator 分配迁移对象的 id:旧 id 写法安全且未被占用时沿用,否则按种类编号。
type idAllocator struct {
	kind string
	used map[string]bool
	n    int
}

func newIDs(kind string) *idAllocator { return &idAllocator{kind: kind, used: map[string]bool{}} }

func (a *idAllocator) take(legacy string) string {
	if safeIDRE.MatchString(legacy) && !a.used[legacy] {
		a.used[legacy] = true
		return legacy
	}
	for {
		a.n++
		id := fmt.Sprintf("migrated-%s-%d", a.kind, a.n)
		if !a.used[id] {
			a.used[id] = true
			return id
		}
	}
}

// build 把旧数据换算成迁移内容。
func build(src *legacySource) *plan {
	b := &builder{
		src:        src,
		p:          &plan{groupItem: map[string]int{}, entryItem: map[string]int{}},
		consumed:   map[string]bool{},
		subIDs:     newIDs("sub"),
		groupIDs:   newIDs("group"),
		entryIDs:   newIDs("rule"),
		subByID:    map[string]string{},
		nodeByTag:  map[string]nodeRef{},
		groupNamed: map[string]groupTarget{},
	}
	b.selections()
	b.subscriptions()
	b.nodes()
	b.groups()
	prof := b.profileObject()
	b.profile(prof)
	b.probe(prof)
	b.selectionLeftovers()
	b.config()
	b.leftovers()
	return b.p
}

// builder 换算过程的状态。
type builder struct {
	src *legacySource
	p   *plan
	// consumed 已处理过的键(旧数据命名空间里的键去掉前缀,界面偏好带 config/ 前缀)。
	consumed map[string]bool

	subIDs, groupIDs, entryIDs *idAllocator
	// subByID 旧订阅 id → 新订阅 id。
	subByID map[string]string
	// nodeByTag 旧节点显示名 → 新面板里能用来匹配它的名字与所属订阅。
	nodeByTag map[string]nodeRef
	// newNodes 迁移后会出现在新面板里的旧节点(所属订阅已迁移的订阅节点与已迁移的手动节点),供核对关键字组。
	newNodes []oldNode
	// groupNamed 旧节点组名 → 引用它时的去向。
	groupNamed map[string]groupTarget
	// sel 旧数据的选择记录:组名或分流名 → 选中的成员名。
	sel map[string]string
	// selUsed 已被换算用到的选择记录。
	selUsed map[string]bool
	// iconCount 带自定义图标的节点组与分流条目数。
	iconCount int
}

// raw 取旧数据命名空间里的条目并记为已处理。
func (b *builder) raw(name string) (string, bool) {
	b.consumed[name] = true
	return b.src.get(name)
}

// cfg 取界面偏好条目并记为已处理。
func (b *builder) cfg(name string) (string, bool) {
	key := configPrefix + name
	b.consumed[key] = true
	v, ok := b.src.kv[key]
	return v, ok
}

// unreadable 条目内容不是预期的 JSON。
func (b *builder) unreadable(section settings.Section, name string) {
	b.p.skipped(section, name, "内容不是预期的 JSON 结构，无法读取")
}
