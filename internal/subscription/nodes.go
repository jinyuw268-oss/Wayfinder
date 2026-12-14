package subscription

import (
	"errors"
	"fmt"
	"regexp"
	"sync"
	"sync/atomic"

	"wayfinder/internal/model"
	"wayfinder/internal/subscription/format"
)

// readContent 把订阅内容读成节点条目:就是 format.Read,放在包内变量后面,单测换成假实现。
var readContent = format.Read

// 节点去向的本地别名,见 model.NodePreviewState。
const (
	stateKept        = model.NodeKept
	stateExcluded    = model.NodeExcluded
	stateDisabled    = model.NodeDisabled
	stateUnsupported = model.NodeUnsupported
)

// linkData 一份订阅内容(一条链接最近一次成功拉到的内容,或内联订阅的文本)及其读取结果。
// 读取结果第一次用到时算一次,之后复用:内容不变就不重复识别,列表、预览与快照都不必反复跑 format.Read。
type linkData struct {
	body []byte
	// persisted 内容已写进缓存目录(从缓存读回的、或已落盘的)。
	persisted atomic.Bool

	once sync.Once
	res  format.Result
	err  error
}

func newLinkData(body []byte) *linkData { return &linkData{body: body} }

// errReadPanic 读取内容时 format 包 panic(程序缺陷)给出的原因;不带 panic 原文,免得带出内容。
var errReadPanic = errors.New("读取时出现内部错误")

// read 返回这份内容的读取结果(只算一次)。读取中途 panic 时按读不出处理(原因为 errReadPanic):
// 拉取协程不会因此让面板退出,已落进缓存的内容在启动时重读也不会让面板反复重启。
// format.Read 自己不接 panic,模糊测试(FuzzRead)照样能发现这类缺陷。
func (l *linkData) read() (format.Result, error) {
	l.once.Do(func() {
		defer func() {
			if recover() != nil {
				l.res, l.err = format.Result{}, errReadPanic
			}
		}()
		l.res, l.err = readContent(l.body)
	})
	return l.res, l.err
}

// plannedItem 一条订阅内容里的节点及其去向,显示名在全局命名阶段填入。
type plannedItem struct {
	rawName string
	typ     model.NodeType
	entry   *format.Entry
	state   model.NodePreviewState
	reason  string
	id      string
	display string
}

// subPlan 一条订阅读出的全部条目(保持内容顺序)。
type subPlan struct {
	sub   model.Subscription
	items []plannedItem
}

// buildPlan 按链接顺序读出内容、合并条目,并按 Include/Exclude(原始名,RE2)筛选、
// 按 DisabledNodes 停用,给每条定去向与稳定 id。sources 按链接顺序给出(内联订阅只有一份),
// 还没有内容的链接为 nil。返回无法识别的内容的说明(按链接序号称呼,不含地址)。
func buildPlan(sub model.Subscription, sources []*linkData) (*subPlan, []string) {
	inc := compileFilter(sub.Include)
	exc := compileFilter(sub.Exclude)
	disabled := make(map[string]bool, len(sub.DisabledNodes))
	for _, n := range sub.DisabledNodes {
		disabled[n] = true
	}

	var readErrs []string
	var items []format.Item
	for i, src := range sources {
		if src == nil || len(src.body) == 0 {
			continue
		}
		res, err := src.read()
		if err != nil {
			readErrs = append(readErrs, contentError(sub, i, err))
			continue
		}
		items = append(items, res.Items...)
	}

	occ := map[string]int{}
	plan := &subPlan{sub: sub}
	for _, it := range items {
		raw := it.Name
		if it.Entry != nil && it.Entry.Name != "" {
			raw = it.Entry.Name
		}
		n := occ[raw]
		occ[raw] = n + 1
		pi := plannedItem{rawName: raw, reason: it.Reason, entry: it.Entry, id: nodeID(sub.ID, raw, n)}
		switch {
		case it.Entry == nil:
			pi.state = stateUnsupported
			pi.typ = model.NodeType(it.Type)
		case inc != nil && !inc.MatchString(raw), exc != nil && exc.MatchString(raw):
			pi.state = stateExcluded
			pi.typ = it.Entry.Type
		case disabled[raw]:
			pi.state = stateDisabled
			pi.typ = it.Entry.Type
		default:
			pi.state = stateKept
			pi.typ = it.Entry.Type
		}
		plan.items = append(plan.items, pi)
	}
	return plan, readErrs
}

// keptCount 统计会进入节点列表的条目数。
func (p *subPlan) keptCount() int {
	n := 0
	for i := range p.items {
		if p.items[i].state == stateKept {
			n++
		}
	}
	return n
}

// failedCount 统计识别失败、被丢弃的条目数。
func (p *subPlan) failedCount() int {
	n := 0
	for i := range p.items {
		if p.items[i].state == stateUnsupported {
			n++
		}
	}
	return n
}

// nodeIDSet 返回会进入节点列表的条目 id 集合,用于刷新前后比对增删。
func (p *subPlan) nodeIDSet() map[string]bool {
	out := map[string]bool{}
	for i := range p.items {
		if p.items[i].state == stateKept {
			out[p.items[i].id] = true
		}
	}
	return out
}

// compileFilter 编译筛选正则;为空或不合法时返回 nil(调用方当作不筛)。
func compileFilter(expr string) *regexp.Regexp {
	if expr == "" {
		return nil
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil
	}
	return re
}

// contentError 组织内容无法识别的说明;远程按链接序号称呼,内联统称内容。
// err 来自 format.Read,按其约定不含内容原文、密码与地址。
func contentError(sub model.Subscription, linkIndex int, err error) string {
	if sub.Source == model.SourceInline {
		return fmt.Sprintf("内容无法识别：%s", err)
	}
	return fmt.Sprintf("第 %d 条链接：内容无法识别：%s", linkIndex+1, err)
}
