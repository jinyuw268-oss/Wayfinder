package ports

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
)

// Paths 运行目录,由 main 按命令行参数算好交给各模块。
type Paths struct {
	// DataDir 持久数据目录(设置、缓存、规则集),需在数据盘上。
	DataDir string
	// RunDir 运行时目录(pid、套接字、临时文件),可以在内存盘。
	RunDir string
	// KernelBin 内核可执行文件路径。
	KernelBin string
	// KernelDir 内核工作目录(config.json、cache.db 等)。
	KernelDir string
	// RuleSetDir 规则集文件目录。
	RuleSetDir string
}

// Env 模块启动时拿到的环境。
type Env struct {
	Hub    *Hub
	Paths  Paths
	Logger *slog.Logger
}

// Module 一个后台模块(定时刷新、调度器、内核守护等)。
type Module struct {
	// Name 模块名(全局唯一),如 "kernel"、"subscription"。
	Name string
	// Order 启动顺序,小的先启动、后停止;取下面的 Order* 常量。
	Order int
	// Start 登记自己提供的接口(Provide)并启动后台工作;ctx 在面板退出时取消。返回错误则面板启动失败。
	Start func(ctx context.Context, env *Env) error
	// Stop 优雅停止,可为空。
	Stop func(ctx context.Context) error
}

// 启动顺序:存储最先,内核其次,其余依赖它们。
const (
	OrderEvents      = 10  // 事件总线
	OrderSettings    = 20  // 设置存储
	OrderAuth        = 30  // 鉴权
	OrderKernel      = 100 // 内核客户端、进程管理、下发
	OrderNodes       = 200 // 订阅与节点
	OrderRouting     = 300 // 分流 / DNS / 透明代理 / 诊断
	OrderProbe       = 400 // 测速与故障转移调度
	OrderRuntime     = 500 // 实时态
	OrderShare       = 600 // 共享网络、备份、订阅分享
	OrderPackaging   = 700 // 迁移等打包期功能
	OrderIntegration = 900 // 依赖其余全部模块的接线,最后启动
)

var (
	modulesMu sync.Mutex
	modules   []Module
)

// RegisterModule 在 init() 里登记模块;重名会 panic。
func RegisterModule(m Module) {
	if m.Name == "" || m.Start == nil {
		panic("ports: module needs Name and Start")
	}
	modulesMu.Lock()
	defer modulesMu.Unlock()
	for _, x := range modules {
		if x.Name == m.Name {
			panic(fmt.Sprintf("ports: module %q registered twice", m.Name))
		}
	}
	modules = append(modules, m)
}

// Modules 返回按 Order、Name 排好序的模块列表。
func Modules() []Module {
	modulesMu.Lock()
	out := slices.Clone(modules)
	modulesMu.Unlock()
	slices.SortStableFunc(out, func(a, b Module) int {
		if a.Order != b.Order {
			return a.Order - b.Order
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

// Command 一个命令行子命令,如 `wayfinder reset-password`。
type Command struct {
	Name    string
	Summary string
	// Run 执行子命令;args 不含子命令名本身。返回错误时进程以非零码退出。
	Run func(ctx context.Context, env *Env, args []string) error
}

var (
	commandsMu sync.Mutex
	commands   = map[string]Command{}
)

// RegisterCommand 在 init() 里登记子命令;重名或与内置子命令(serve / version / help)同名会 panic。
func RegisterCommand(c Command) {
	switch c.Name {
	case "", "serve", "version", "help":
		panic(fmt.Sprintf("ports: command name %q is reserved", c.Name))
	}
	if c.Run == nil {
		panic("ports: command needs Run")
	}
	commandsMu.Lock()
	defer commandsMu.Unlock()
	if _, dup := commands[c.Name]; dup {
		panic(fmt.Sprintf("ports: command %q registered twice", c.Name))
	}
	commands[c.Name] = c
}

// Commands 返回按名字排序的子命令。
func Commands() []Command {
	commandsMu.Lock()
	defer commandsMu.Unlock()
	out := make([]Command, 0, len(commands))
	for _, c := range commands {
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Command) int { return strings.Compare(a.Name, b.Name) })
	return out
}
