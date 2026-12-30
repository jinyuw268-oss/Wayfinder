package subscription

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// clock 可注入的时钟,便于单测定时逻辑而不真等。
type clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

type realClock struct{}

func (realClock) Now() time.Time                         { return time.Now() }
func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// subState 一条订阅的运行态。远程订阅的内容按链接指纹存放(见 cache.go),另落盘到缓存。
type subState struct {
	links       map[string]*linkData // 链接指纹 → 最近一次成功拉到的内容
	linkOK      map[string]bool      // 链接指纹 → 最近一次是否成功
	inline      *linkData            // 内联订阅的内容(文本不变就复用读取结果)
	lastSuccess time.Time            // 最近一次刷新成功的时刻(远程订阅要全部链接都成功)
	lastAttempt time.Time
	failCount   int
	traffic     *model.SubscriptionTraffic
	usage       usageMark
	lastError   string
	nodeIDs     map[string]bool // 当前会进入节点列表的节点 id(每次重算与刷新后更新),刷新时据此比对增删
	updating    bool            // 有刷新在进行(或排在进行中的那次后面)
	queued      bool            // 已到点,在定时队列里等着错开发起
}

// usageMark 最近一次成功拉取的响应是否给出了上传与下载两项用量。
type usageMark string

const (
	usageUnrecorded usageMark = "" // 还没有记录:没有成功拉取过,或缓存里没有这一项
	usageReported   usageMark = "reported"
	usageAbsent     usageMark = "absent"
)

func newSubState() *subState {
	return &subState{links: map[string]*linkData{}, linkOK: map[string]bool{}, nodeIDs: map[string]bool{}}
}

// Service 订阅服务:拉取、合并、命名、定时刷新,并对外提供当前节点(ports.NodeSource)。
type Service struct {
	hub      *ports.Hub
	store    settings.Store
	logger   *slog.Logger
	clock    clock
	cacheDir string
	// dial 拉取时建立连接的函数;为空时用标准库的拨号(单测换成不做 DNS 查询的假实现)。
	dial func(ctx context.Context, network, addr string) (net.Conn, error)

	fetchTimeout time.Duration
	maxBytes     int
	// stagger 定时队列里相邻两次刷新的间隔(启动补拉、多条同时到点时错开发起)。
	stagger time.Duration

	// ctx 服务的生命周期:后台刷新、定时循环与下发都在它下面运行,stop 时取消并等它们退出。
	ctx     context.Context
	cancel  context.CancelFunc
	bgMu    sync.Mutex
	stopped bool
	wg      sync.WaitGroup

	recomputeMu sync.Mutex // 快照重算串行执行:读设置与算快照都在锁内,旧文档不会覆盖新快照
	cacheMu     sync.Mutex // 缓存目录的写入与删除串行执行

	mu           sync.Mutex // 保护以下字段
	states       map[string]*subState
	flights      map[string]*flight
	queue        []string // 到点后等待错开发起的订阅 id
	current      []ports.NodeDefinition
	counts       map[string]int // 订阅 id → 当前内容里会进入节点列表的条目数(停用的订阅也算)
	sig          string
	productGraph productCatalogView
	applyPending bool

	wake     chan struct{}
	kick     chan struct{}
	unsub    func()
	stopOnce sync.Once
}

// active 当前已启动的订阅服务;接口处理经它工作,未启动时回 unavailable。
var active atomic.Pointer[Service]

func init() {
	ports.RegisterModule(ports.Module{Name: "subscription", Order: ports.OrderNodes, Start: moduleStart, Stop: moduleStop})
}

// moduleStart 设置存储取不到时启动失败:订阅的配置只在设置里,没有它无法降级运行。
func moduleStart(ctx context.Context, env *ports.Env) error {
	store, err := ports.Lookup[settings.Store](env.Hub)
	if err != nil {
		return fmt.Errorf("订阅模块需要设置存储：%w", err)
	}
	svc := newService(env.Hub, store, env.Paths, env.Logger, realClock{})
	svc.startBackground(ctx)
	active.Store(svc)
	return nil
}

func moduleStop(ctx context.Context) error {
	if svc := active.Swap(nil); svc != nil {
		return svc.stop(ctx)
	}
	return nil
}

func newService(hub *ports.Hub, store settings.Store, paths ports.Paths, logger *slog.Logger, clk clock) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	if clk == nil {
		clk = realClock{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{
		hub: hub, store: store, logger: logger, clock: clk,
		cacheDir:     filepath.Join(paths.DataDir, "subscriptions"),
		fetchTimeout: defaultFetchTimeout,
		maxBytes:     defaultMaxBytes,
		stagger:      refreshStagger,
		ctx:          ctx,
		cancel:       cancel,
		states:       map[string]*subState{},
		flights:      map[string]*flight{},
		counts:       map[string]int{},
		wake:         make(chan struct{}, 1),
		kick:         make(chan struct{}, 1),
	}
}

// startBackground 从缓存恢复节点、订阅设置变更、Provide NodeSource,并启动定时循环与错开发起刷新的队列。
// ctx(模块的 ctx)结束时服务随之停止。
func (svc *Service) startBackground(ctx context.Context) {
	context.AfterFunc(ctx, svc.cancel)
	if doc, err := svc.store.Load(ctx); err == nil {
		svc.restoreFromCache(doc)
	} else {
		svc.logger.Warn("订阅模块启动时读取设置失败", "err", err)
	}
	svc.recompute(ctx)
	svc.mu.Lock()
	svc.applyPending = false // 启动时内核按当前设置部署,不必再下发一次
	svc.mu.Unlock()
	svc.unsub = svc.store.Subscribe(svc.onStoreChange)
	ports.Provide[ports.NodeSource](svc.hub, svc)
	svc.goBackground(svc.run)
	svc.goBackground(svc.launcher)
}

// stop 停止接收新的后台工作,取消进行中的拉取与下发,并等后台 goroutine 退出(最多等到 ctx 结束)。
func (svc *Service) stop(ctx context.Context) error {
	svc.stopOnce.Do(func() {
		if svc.unsub != nil {
			svc.unsub()
		}
		svc.bgMu.Lock()
		svc.stopped = true
		svc.bgMu.Unlock()
		svc.cancel()
	})
	done := make(chan struct{})
	go func() { svc.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// goBackground 在服务生命周期内起一个后台 goroutine;服务已停止时不起,返回 false。
func (svc *Service) goBackground(fn func()) bool {
	svc.bgMu.Lock()
	defer svc.bgMu.Unlock()
	if svc.stopped {
		return false
	}
	svc.wg.Add(1)
	go func() {
		defer svc.wg.Done()
		fn()
	}()
	return true
}

// Nodes 实现 ports.NodeSource:返回当前内存快照,不触发拉取。
func (svc *Service) Nodes(context.Context) ([]ports.NodeDefinition, error) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	out := make([]ports.NodeDefinition, len(svc.current))
	copy(out, svc.current)
	return out, nil
}

// stateForLocked 取或建一条订阅的运行态(调用方持有 svc.mu)。
func (svc *Service) stateForLocked(id string) *subState {
	st := svc.states[id]
	if st == nil {
		st = newSubState()
		svc.states[id] = st
	}
	return st
}

// safeCacheID 能直接用作缓存目录名的订阅 id 写法,与迁移工具沿用旧 id 的规则一致:字母或数字开头,
// 只含字母、数字与 _ . -,最长 64 个字符。空串、"."、".." 与带路径分隔符的写法都不匹配。
var safeCacheID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// cacheDirFor 一条订阅的缓存目录。订阅 id 来自设置,恢复的备份等外来内容里可能是任何写法:id 不是安全写法、
// 或拼出的路径不是 subscriptions 目录的直接子目录时返回 false,调用方不建、不读、不删缓存。
func (svc *Service) cacheDirFor(id string) (string, bool) {
	if !safeCacheID.MatchString(id) {
		return "", false
	}
	dir := filepath.Join(svc.cacheDir, id)
	if filepath.Dir(dir) != filepath.Clean(svc.cacheDir) {
		return "", false
	}
	return dir, true
}

// splitURLs 把订阅链接列表规整成一行一个:按换行拆开、去空白、丢空行。
func splitURLs(raw []string) []string {
	var out []string
	for _, line := range raw {
		for _, part := range strings.FieldsFunc(line, func(r rune) bool { return r == '\n' || r == '\r' }) {
			if p := strings.TrimSpace(part); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func findSub(doc *settings.Document, id string) (model.Subscription, bool) {
	for _, s := range doc.Subscriptions {
		if s.ID == id {
			return s, true
		}
	}
	return model.Subscription{}, false
}

func diffCount(oldIDs, newIDs map[string]bool) (added, removed int) {
	for id := range newIDs {
		if !oldIDs[id] {
			added++
		}
	}
	for id := range oldIDs {
		if !newIDs[id] {
			removed++
		}
	}
	return added, removed
}

// newSubscriptionID 生成后端订阅 id。
func newSubscriptionID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "s-" + hex.EncodeToString(b[:])
}
