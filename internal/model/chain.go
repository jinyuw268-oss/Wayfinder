package model

// Chain 链式代理:Hops[0] 是第一跳(先连上它),最后一个是出口;每一跳经前一跳拨号。
// 内核里链以 Name 为出站标签,跳点按名字指向当前对象,替换某一跳不需要重启内核。
type Chain struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	Enabled bool        `json:"enabled"`
	Hops    []MemberRef `json:"hops"`
	// Mark 线路标记,与节点组共用编号。创建时由服务端分配。
	Mark *LineMark `json:"mark,omitempty"`
}
