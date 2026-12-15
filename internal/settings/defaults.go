package settings

import (
	"fmt"
	"slices"
	"sync"

	"wayfinder/internal/model"
)

// DefaultsFunc 填入某个部分的出厂默认值。只改自己负责的部分。
type DefaultsFunc func(doc *Document)

var (
	defaultsMu sync.Mutex
	defaults   = map[Section]DefaultsFunc{}
)

// RegisterDefaults 由负责该部分的功能包在 init() 里调用;未知部分或重复登记会 panic。
func RegisterDefaults(section Section, fn DefaultsFunc) {
	defaultsMu.Lock()
	defer defaultsMu.Unlock()
	if !slices.Contains(AllSections, section) {
		panic(fmt.Sprintf("settings: unknown section %q", section))
	}
	if _, dup := defaults[section]; dup {
		panic(fmt.Sprintf("settings: defaults for %q registered twice", section))
	}
	defaults[section] = fn
}

// NewDefault 返回出厂默认文档:列表一律为空切片(JSON 为 []),各部分按登记的默认值填写,
// 没有登记的部分保持零值。
func NewDefault() *Document {
	doc := &Document{
		SchemaVersion: SchemaVersion,
		Subscriptions: []model.Subscription{},
		Groups:        []model.Group{},
		Routing:       Routing{Entries: []model.RoutingEntry{}},
		Terminals:     []model.TerminalPolicy{},
		StrictDevices: []model.StrictDevice{},
		Chains:        []model.Chain{},
		SharedServers: []model.SharedServer{},
		ShareLinks:    []model.ShareLink{},
		DNS:           DNS{ProxyServers: []DNSServer{}, DirectServers: []DNSServer{}},
	}
	ApplyDefaults(doc, AllSections...)
	return doc
}

// ApplyDefaults 对指定部分重新填入默认值(恢复默认、升级补齐新部分时用)。
func ApplyDefaults(doc *Document, sections ...Section) {
	defaultsMu.Lock()
	fns := make([]DefaultsFunc, 0, len(sections))
	for _, s := range sections {
		if fn, ok := defaults[s]; ok {
			fns = append(fns, fn)
		}
	}
	defaultsMu.Unlock()
	for _, fn := range fns {
		fn(doc)
	}
}
