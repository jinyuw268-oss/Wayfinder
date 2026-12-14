package kconfig

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// Stage 生成阶段,小的先执行。各阶段归属见包文档。
type Stage int

const (
	StageBase         Stage = 100
	StageOutbounds    Stage = 200
	StageChains       Stage = 250
	StageDNS          Stage = 300
	StageInbounds     Stage = 400
	StageRoute        Stage = 500
	StageExperimental Stage = 800
	StageFinalize     Stage = 900
)

// Contributor 负责配置的一段。Contribute 只往 cfg 里追加或填写自己那一段,不删改别人的部分;
// 需要别的模块的数据时经 ports.Use 从 ctx 里取接口(如 NodeSource),取不到就返回该错误,不得自行编造。
type Contributor interface {
	// Name 全局唯一,如 "routing.target"、"outbound.groups"。
	Name() string
	Stage() Stage
	Contribute(ctx context.Context, in *Input, cfg *Config) error
}

var (
	contributorsMu sync.Mutex
	contributors   []Contributor
)

// Register 在 init() 里登记;重名会 panic。
func Register(c Contributor) {
	contributorsMu.Lock()
	defer contributorsMu.Unlock()
	for _, x := range contributors {
		if x.Name() == c.Name() {
			panic(fmt.Sprintf("kconfig: contributor %q registered twice", c.Name()))
		}
	}
	contributors = append(contributors, c)
}

// Contributors 按 Stage、Name 排序返回。生成器依次调用。
func Contributors() []Contributor {
	contributorsMu.Lock()
	out := slices.Clone(contributors)
	contributorsMu.Unlock()
	slices.SortStableFunc(out, func(a, b Contributor) int {
		if a.Stage() != b.Stage() {
			return int(a.Stage() - b.Stage())
		}
		return strings.Compare(a.Name(), b.Name())
	})
	return out
}

// Input 一次生成的只读输入。
type Input struct {
	// Settings 设置快照,只读。
	Settings *settings.Document
	// Capabilities 目标内核具备的能力。
	Capabilities []model.KernelCapability
	Paths        ports.Paths

	nodesOnce sync.Once
	nodes     []ports.NodeDefinition
	nodesErr  error
}

// NewInput 构造输入。
func NewInput(doc *settings.Document, caps []model.KernelCapability, paths ports.Paths) *Input {
	return &Input{Settings: doc, Capabilities: caps, Paths: paths}
}

// Has 报告目标内核是否具备某能力。
func (in *Input) Has(c model.KernelCapability) bool {
	return slices.Contains(in.Capabilities, c)
}

// Nodes 返回当前节点定义(经 ports.NodeSource,每次生成只取一次)。
func (in *Input) Nodes(ctx context.Context) ([]ports.NodeDefinition, error) {
	in.nodesOnce.Do(func() {
		src, err := ports.Use[ports.NodeSource](ctx)
		if err != nil {
			in.nodesErr = err
			return
		}
		in.nodes, in.nodesErr = src.Nodes(ctx)
	})
	return in.nodes, in.nodesErr
}
