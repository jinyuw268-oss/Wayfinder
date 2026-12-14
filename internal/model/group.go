package model

// RefKind 引用对象的种类。
type RefKind string

const (
	RefNode   RefKind = "node"   // 节点(Node.ID)
	RefGroup  RefKind = "group"  // 节点组(Group.ID)
	RefChain  RefKind = "chain"  // 链式代理(Chain.ID)
	RefDirect RefKind = "direct" // 直连,ID 为空
	RefReject RefKind = "reject" // 拒绝,ID 为空
)

// EnumValues 供前端类型生成。
func (RefKind) EnumValues() []string {
	return []string{string(RefNode), string(RefGroup), string(RefChain), string(RefDirect), string(RefReject)}
}

// MemberRef 对节点 / 组 / 链 / 直连 / 拒绝的引用;按 id 引用,改名不失效。
type MemberRef struct {
	Kind RefKind `json:"kind"`
	ID   string  `json:"id,omitempty"`
}

// ExitRef 出口引用(分流条目、终端策略、共享网络的出口),与 MemberRef 同形。
type ExitRef = MemberRef

// GroupType 节点组类型。
type GroupType string

const (
	GroupURLTest  GroupType = "urltest"  // 按延迟自动择优(内核执行)
	GroupSelector GroupType = "selector" // 手动选择
	GroupFailover GroupType = "failover" // 故障转移:按页签优先级切换(面板调度,内核里是 selector)
)

// EnumValues 供前端类型生成。
func (GroupType) EnumValues() []string {
	return []string{string(GroupURLTest), string(GroupSelector), string(GroupFailover)}
}

// MemberMode 组成员的取法。
type MemberMode string

const (
	MembersStatic  MemberMode = "static"  // 只用 Refs 列出的成员
	MembersDynamic MemberMode = "dynamic" // Refs 之后再按订阅与名称规则自动收入节点
)

// EnumValues 供前端类型生成。
func (MemberMode) EnumValues() []string {
	return []string{string(MembersStatic), string(MembersDynamic)}
}

// GroupMembers 组成员。最终成员 = Refs(按序)+ 动态模式下筛出的节点(按订阅顺序与节点顺序)。
type GroupMembers struct {
	Mode MemberMode  `json:"mode"`
	Refs []MemberRef `json:"refs,omitempty"`
	// SubscriptionIDs 动态模式的来源订阅;为空表示全部订阅。
	SubscriptionIDs []string `json:"subscriptionIds,omitempty"`
	// Include / Exclude 动态模式按节点显示名筛选的正则(RE2 语法),为空不筛。
	Include string `json:"include,omitempty"`
	Exclude string `json:"exclude,omitempty"`
	// MaxRate 倍率上限。省略表示不设上限;设了则须大于 0 且不超过 100,等于上限的节点保留。
	MaxRate *float64 `json:"maxRate,omitempty"`
	// ExcludeUnmarked 为真时去掉未标明倍率的节点。默认关。
	ExcludeUnmarked bool `json:"excludeUnmarked,omitzero"`
}

// LineMark 线路标记。Color 为 0–11,0 是合法颜色,不能省略。Number 从 1 起,节点组与链式代理共用。
// 新建取两边都还没用到的最小正整数,删掉的编号可以再发给新建对象;已有对象的编号保持不变。
type LineMark struct {
	Color  int `json:"color"`
	Number int `json:"number"`
}

// ProbeParams 测速参数;零值字段表示沿用全局测速设置(settings.Probe)。
type ProbeParams struct {
	URL string `json:"url,omitempty"`
	// AcceptStatus 可接受状态码,写法如 "204"、"200-299"、"200-299/302";空表示任意应答都算通。
	AcceptStatus string `json:"acceptStatus,omitempty"`
	TimeoutMs    int    `json:"timeoutMs,omitzero"`
	// IntervalSec 自动择优组的检查间隔。
	IntervalSec int `json:"intervalSec,omitzero"`
	// ToleranceMs 自动择优组的切换容差。
	ToleranceMs int `json:"toleranceMs,omitzero"`
}

// LaneMode 故障转移页签内挑节点的方式。
type LaneMode string

const (
	LaneAuto   LaneMode = "auto"   // 页签内按测速自动择优
	LaneManual LaneMode = "manual" // 页签内在代理页手动选择
)

// EnumValues 供前端类型生成。
func (LaneMode) EnumValues() []string {
	return []string{string(LaneAuto), string(LaneManual)}
}

// FailoverLane 故障转移组的一个页签;页签按数组顺序为优先级,当前页签不通才切到下一个。
type FailoverLane struct {
	Name    string       `json:"name,omitempty"`
	Mode    LaneMode     `json:"mode"`
	Members GroupMembers `json:"members"`
}

// Group 节点组配置。
type Group struct {
	ID   string    `json:"id"`
	Name string    `json:"name"`
	Type GroupType `json:"type"`
	// Members urltest / selector 的成员;failover 用 Lanes。
	Members GroupMembers `json:"members"`
	// Lanes 故障转移页签,至少两个且各含一个有效成员。
	Lanes []FailoverLane `json:"lanes,omitempty"`
	Probe ProbeParams    `json:"probe"`
	// Mark 线路标记。创建时由服务端分配,不采用客户端提交的值。直连与拒绝不使用本标记。
	Mark *LineMark `json:"mark,omitempty"`
	// Hidden 不在代理页展示(仍可被引用)。
	Hidden bool `json:"hidden,omitzero"`
}

// GroupMemberView 组成员的运行时视图。
type GroupMemberView struct {
	Ref  MemberRef `json:"ref"`
	Name string    `json:"name"`
	// Type 成员类型:节点协议或组类型,直连 / 拒绝为 direct / reject。
	Type     string    `json:"type"`
	Probe    NodeProbe `json:"probe"`
	Selected bool      `json:"selected"`
	// Rate 节点成员的倍率。非节点成员省略。
	Rate *NodeRate `json:"rate,omitempty"`
}

// GroupView 组的运行时视图(代理页)。
type GroupView struct {
	ID   string    `json:"id"`
	Name string    `json:"name"`
	Type GroupType `json:"type"`
	// Now 内核当前选中的成员显示名;内核未运行时为空。
	Now     string            `json:"now,omitempty"`
	Members []GroupMemberView `json:"members"`
	// ActiveLane 故障转移当前生效的页签序号(从 0 起)。
	// 缺失 = 生效页签未知:内核没报该组(含内核未运行),或该组当前成员不在它的成员列表里。
	ActiveLane *int `json:"activeLane,omitempty"`
	// Probe 生效的测速参数(已合并全局设置)。
	Probe ProbeParams `json:"probe"`
	Alive int         `json:"alive"`
	Total int         `json:"total"`
	// ExcludedByRate 本次因倍率上限或「排除未标明」而未进入成员列表的节点数。名称规则拿掉的不计入。
	// 故障转移的成员列表是各页签按顺序合并、按显示名去重,不是只含当前生效页签。
	// 计数是各页签拿掉的个数相加,同一个节点在两个页签里都被拿掉时计两次。
	ExcludedByRate int `json:"excludedByRate,omitzero"`
}

// ProxiesView 代理页数据:组(按配置顺序)与全部节点。
type ProxiesView struct {
	Groups []GroupView `json:"groups"`
	Nodes  []Node      `json:"nodes"`
	// KernelRunning 读到了内核里各组的当前状态;为 false 时 Now / 选中状态 / 生效页签不可用,原因见 KernelError。
	KernelRunning bool `json:"kernelRunning"`
	// KernelError KernelRunning 为 false 时读取内核失败的原因:内核未运行或模块未接线为 unavailable,
	// 管理接口不可达为 kernel_unreachable,返回非 2xx 为 kernel_rejected,等待应答超时为 timeout。
	KernelError *Error `json:"kernelError,omitempty"`
}

// SelectRequest 手动选择组成员。
type SelectRequest struct {
	Member MemberRef `json:"member"`
}

// OrderRequest 按 id 列表重排对象。
type OrderRequest struct {
	IDs []string `json:"ids"`
}
