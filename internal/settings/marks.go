package settings

import "wayfinder/internal/model"

// DefaultWatchSites 出厂与从结构版本 1 升级时共用的常用网站。
// 只在用户还没有 sites 时填入;清空之后保持空列表。
func DefaultWatchSites() []WatchSite {
	return []WatchSite{
		{Name: "Google", URL: "https://www.google.com/generate_204"},
		{Name: "YouTube", URL: "https://www.youtube.com/generate_204"},
		{Name: "GitHub", URL: "https://github.com/"},
		{Name: "ChatGPT", URL: "https://chatgpt.com/"},
	}
}

// FillMissingMarks 给还没有线路标记的节点组、再给链式代理补标记。
// 已有编号的保持不动,新编号接在当前最大编号之后;一个都没有时从 1 起。
// 颜色按编号在 12 色里循环,0 是第一种颜色。
func FillMissingMarks(doc *Document) {
	next := 1
	for i := range doc.Groups {
		if doc.Groups[i].Mark != nil && doc.Groups[i].Mark.Number >= next {
			next = doc.Groups[i].Mark.Number + 1
		}
	}
	for i := range doc.Chains {
		if doc.Chains[i].Mark != nil && doc.Chains[i].Mark.Number >= next {
			next = doc.Chains[i].Mark.Number + 1
		}
	}
	for i := range doc.Groups {
		if doc.Groups[i].Mark == nil {
			doc.Groups[i].Mark = lineMark(next)
			next++
		}
	}
	for i := range doc.Chains {
		if doc.Chains[i].Mark == nil {
			doc.Chains[i].Mark = lineMark(next)
			next++
		}
	}
}

func lineMark(n int) *model.LineMark {
	return &model.LineMark{Color: (n - 1) % 12, Number: n}
}

// StabilizeLineMarks 让备份恢复之后编号仍然不撞车。
// survivorGroups / survivorChains 是这次写入之前就已经在文档里的前若干个组和链,它们已经占用的正整数编号保持不动。
// 缺标记、编号小于 1、或编号与更早保住的对象重复时,按新建规则补一个空号。先保住的组,再保住的链,然后才是新写入的。
func StabilizeLineMarks(doc *Document, survivorGroups, survivorChains int) {
	if survivorGroups < 0 || survivorGroups > len(doc.Groups) {
		survivorGroups = len(doc.Groups)
	}
	if survivorChains < 0 || survivorChains > len(doc.Chains) {
		survivorChains = len(doc.Chains)
	}
	var items []**model.LineMark
	for i := 0; i < survivorGroups; i++ {
		items = append(items, &doc.Groups[i].Mark)
	}
	for i := 0; i < survivorChains; i++ {
		items = append(items, &doc.Chains[i].Mark)
	}
	for i := survivorGroups; i < len(doc.Groups); i++ {
		items = append(items, &doc.Groups[i].Mark)
	}
	for i := survivorChains; i < len(doc.Chains); i++ {
		items = append(items, &doc.Chains[i].Mark)
	}
	used := map[int]bool{}
	var redo []**model.LineMark
	for _, m := range items {
		if *m != nil && (*m).Number >= 1 && !used[(*m).Number] {
			used[(*m).Number] = true
			continue
		}
		redo = append(redo, m)
	}
	for _, m := range redo {
		*m = nil
	}
	for _, m := range redo {
		*m = NextLineMark(doc)
	}
}

// NextLineMark 新建组或链时分配标记:编号是组和链都还没用到的最小正整数,
// 颜色是当前用得最少的一种,一样少时取序号小的。
func NextLineMark(doc *Document) *model.LineMark {
	used := map[int]bool{}
	colors := make([]int, 12)
	note := func(m *model.LineMark) {
		if m == nil || m.Number < 1 {
			return
		}
		used[m.Number] = true
		if m.Color >= 0 && m.Color < len(colors) {
			colors[m.Color]++
		}
	}
	for i := range doc.Groups {
		note(doc.Groups[i].Mark)
	}
	for i := range doc.Chains {
		note(doc.Chains[i].Mark)
	}
	n := 1
	for used[n] {
		n++
	}
	color := 0
	for i := 1; i < len(colors); i++ {
		if colors[i] < colors[color] {
			color = i
		}
	}
	return &model.LineMark{Color: color, Number: n}
}

// MergeLineMark 修改组或链时保留库存编号,只接受 0–11 的颜色。
// 客户端没带标记时原样保留。库存还没有标记时按新建规则补一个编号,再采用提交的颜色。
func MergeLineMark(doc *Document, old, incoming *model.LineMark) (*model.LineMark, error) {
	base := old
	if base == nil {
		base = NextLineMark(doc)
	}
	out := *base
	if incoming == nil {
		return &out, nil
	}
	if incoming.Color < 0 || incoming.Color > 11 {
		return nil, model.Errorf(model.CodeBadRequest, "线路标记的颜色须在 0 到 11 之间")
	}
	out.Color = incoming.Color
	out.Number = base.Number
	return &out, nil
}
