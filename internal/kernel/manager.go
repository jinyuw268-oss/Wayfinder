package kernel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

var _ ports.KernelController = (*Manager)(nil)

// procTiming 进程管理的各项时限;测试里换成很短的值。
type procTiming struct {
	readyTimeout time.Duration // 启动后等就绪的上限
	readyPoll    time.Duration // 就绪检查的间隔
	callTimeout  time.Duration // 就绪检查里单次管理接口调用的上限
	stopTimeout  time.Duration // SIGTERM 后等进程退出的上限,超时即 SIGKILL
	killWait     time.Duration // SIGKILL 后等进程退出的上限
	portRelease  time.Duration // 进程退出后等管理接口端口释放的上限
	portPoll     time.Duration
	probeTimeout time.Duration // 探测启动时等 /version 能答的上限
	probeCall    time.Duration // 能力探测调用的上限
	stableAfter  time.Duration // 运行满这么久再崩溃不算「启动后不久崩溃」,并清零计数
	backoff      []time.Duration
	applyWindow  time.Duration // 下发请求的合并窗口
}

func defaultProcTiming() procTiming {
	return procTiming{
		readyTimeout: 20 * time.Second,
		readyPoll:    200 * time.Millisecond,
		callTimeout:  3 * time.Second,
		stopTimeout:  10 * time.Second,
		killWait:     5 * time.Second,
		portRelease:  5 * time.Second,
		portPoll:     100 * time.Millisecond,
		probeTimeout: 5 * time.Second,
		probeCall:    10 * time.Second,
		stableAfter:  2 * time.Minute,
		backoff:      []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second},
		applyWindow:  300 * time.Millisecond,
	}
}

// managerOptions 管理器的依赖。Builder、Planner、NewClient 由接线方(module.go)给出,测试里换成假实现;
// 其余为空时取缺省实现。
type managerOptions struct {
	Paths  ports.Paths
	Hub    *ports.Hub
	Logger *slog.Logger

	Builder configBuilder
	Planner outboundPlanner
	// NewClient 建一个指向给定地址的管理接口客户端:管理器用它建自己的客户端(地址取自 endpoint),
	// 探测启动时也用它建指向临时内核的客户端。
	NewClient func(endpoint func() (ClashEndpoint, error)) clashAPI

	Launcher  kernelLauncher
	Conflicts conflictDetector
	// ProbePort 端口是否可用(缺省真实绑定一次)。
	ProbePort func(network, addr string) error
	// PickPort 探测启动用的回环空闲端口(缺省由系统分配)。
	PickPort func() (int, error)
	// ProcFS 根对应系统根目录的文件系统,查端口占用进程用(缺省 /)。
	ProcFS fs.FS
	Timing *procTiming
}

// Manager 内核进程管理:实现 ports.KernelController,并持有 ports.Applier 的实现(applier)。
//
// 同一时刻只做一个操作:opMu 串行化启动、停止、重启、部署、守护重启与下发;Status 只取 mu,
// 不被长操作阻塞。
type Manager struct {
	paths     ports.Paths
	hub       *ports.Hub
	bus       ports.Bus
	log       *slog.Logger
	kernelLog io.Writer
	builder   configBuilder
	planner   outboundPlanner
	newClient func(endpoint func() (ClashEndpoint, error)) clashAPI
	clash     clashAPI
	launcher  kernelLauncher
	conflicts conflictDetector
	probePort func(network, addr string) error
	pickPort  func() (int, error)
	procFS    fs.FS
	t         procTiming
	applier   *Applier

	// base 带 Hub、永不取消的 context(发布状态时读设置用);bg 后台工作(守护重启、下发)用,shutdown 时取消。
	base     context.Context
	bg       context.Context
	bgCancel context.CancelFunc

	opMu sync.Mutex

	mu      sync.Mutex
	state   model.KernelState
	proc    *runningKernel
	failErr *model.Error // failed 时的原因
	fbErr   *model.Error // 正在跑直连兜底时,改用兜底的原因
	lastOp  *model.KernelOperation
	// epoch 每次手动操作(及下发触发的重新部署)加一;等待中的自动重启发现它变了就作废。
	epoch         uint64
	crash         crashState
	backoffCancel context.CancelFunc
	// dirty 等待自动重启期间收到过下发请求,重启成功后补一次部署。
	dirty bool
	// capsRedeploys 因能力与生成时不符而连续安排的重新部署次数(防止来回重启)。
	capsRedeploys int
	caps          []model.KernelCapability      // 当前内核文件的能力集(未运行时展示)
	kver          *kernelVersion                // version 子命令读到的版本与构建信息
	tproxy        *model.TransparentProxyStatus // 最近一次透明代理降级事件(透明代理模块发布,内核重启后保留)
	ownPIDs       map[int]bool                  // 探测用的临时内核

	// capsMu 保护 printMemo 与 capabilities.json 的读改写。
	capsMu    sync.Mutex
	printMemo kernelPrint
}

// runningKernel 一个由面板启动的内核进程。
type runningKernel struct {
	p         kernelProcess
	pid       int
	startedAt time.Time
	// config 进程启动时所用的配置(热替换成功后换成新配置);view 由它读出。
	config   []byte
	view     configView
	fallback bool
	genCaps  []model.KernelCapability // 生成配置时依据的能力
	caps     []model.KernelCapability // 就绪后探测得到的能力
	version  string                   // 管理接口 /version 的值(去掉程序名)
	out      *ringBuffer
	// stopping 由面板主动停止,退出不算崩溃;受 Manager.mu 保护。
	stopping bool
	// Read-only route provenance, invalidated under mu before an apply can
	// affect running outbounds or generated local files.
	productRouteProof productRouteProof
	productRoutes     *ports.ProductRouteGeneration
}

func newManager(o managerOptions) (*Manager, error) {
	if o.Builder == nil || o.Planner == nil || o.NewClient == nil {
		return nil, errors.New("kernel: manager needs Builder, Planner and NewClient")
	}
	if o.Hub == nil {
		return nil, errors.New("kernel: manager needs a Hub")
	}
	bus, err := ports.Lookup[ports.Bus](o.Hub)
	if err != nil {
		return nil, err
	}
	m := &Manager{
		paths:     o.Paths,
		hub:       o.Hub,
		bus:       bus,
		log:       o.Logger,
		builder:   o.Builder,
		planner:   o.Planner,
		newClient: o.NewClient,
		launcher:  o.Launcher,
		conflicts: o.Conflicts,
		probePort: o.ProbePort,
		pickPort:  o.PickPort,
		procFS:    o.ProcFS,
		t:         defaultProcTiming(),
		state:     model.KernelStopped,
		caps:      []model.KernelCapability{},
		ownPIDs:   map[int]bool{},
	}
	if o.Timing != nil {
		m.t = *o.Timing
	}
	// 内核以 -D 切换工作目录,相对路径会落到别处:一律换成绝对路径。
	for _, p := range []*string{&m.paths.KernelBin, &m.paths.KernelDir} {
		if *p != "" {
			if abs, err := filepath.Abs(*p); err == nil {
				*p = abs
			}
		}
	}
	if m.log == nil {
		m.log = slog.Default()
	}
	if m.launcher == nil {
		m.launcher = execLauncher{}
	}
	if m.conflicts == nil {
		m.conflicts = newConflictScanner()
	}
	if m.probePort == nil {
		m.probePort = probePortBind
	}
	if m.pickPort == nil {
		m.pickPort = pickLoopbackPort
	}
	if m.procFS == nil {
		m.procFS = os.DirFS("/")
	}
	m.kernelLog = &lineLogger{log: m.log}
	m.base = ports.WithHub(context.Background(), o.Hub)
	m.bg, m.bgCancel = context.WithCancel(m.base)
	m.clash = o.NewClient(m.endpoint)
	m.applier = &Applier{m: m}
	return m, nil
}

// run 启动后台工作:订阅透明代理降级事件、读取内核版本。module.go 在模块 Start 里调用一次。
func (m *Manager) run() {
	m.watchEvents()
	go m.loadKernelInfo(m.bg)
}

// shutdown 面板退出时调用:不再自动重启,停掉内核并确认退出;不改开机自启。
//
// 等待受 ctx 约束:ctx 先结束时返回 timeout,停内核在后台照常做完(先等进行中的操作结束,再 SIGTERM,限时内
// 没退出才 SIGKILL)。面板进程若先退出,内核由 Pdeathsig 收到 SIGTERM,照常撤掉自己的规则后退出(process_linux.go)。
// 到期不提前 SIGKILL:强杀让内核来不及撤掉 auto_redirect 的 nft 规则与策略路由,局域网会断到下次启动内核。
func (m *Manager) shutdown(ctx context.Context) error {
	m.bgCancel()
	done := make(chan error, 1)
	go func() { done <- m.stopForExit() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return model.NewError(model.CodeTimeout, "等待内核停止超时（停止仍在后台进行）")
	}
}

// stopForExit shutdown 的实际工作:等进行中的操作结束,停掉内核并确认退出。
func (m *Manager) stopForExit() error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.takeOver()
	rk := m.current()
	if rk == nil {
		return nil
	}
	m.setState(model.KernelStopping)
	err := m.halt(rk)
	m.mu.Lock()
	m.state = model.KernelStopped
	m.mu.Unlock()
	m.publishState()
	if err != nil {
		return err
	}
	return nil
}

// closing 面板是否正在退出(shutdown 已调用)。
func (m *Manager) closing() bool {
	return m.bg.Err() != nil
}

// clashClient 管理器使用、并作为 ports.Clash 提供给其他模块的客户端。
func (m *Manager) clashClient() clashAPI {
	return m.clash
}

// endpoint 给客户端用的地址与密钥:取当前进程启动时所用配置里的 external_controller 与 secret,
// 而不是设置里的值(改了设置但还没重启时,旧进程仍按旧地址与密钥应答)。
func (m *Manager) endpoint() (ClashEndpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.proc == nil {
		return ClashEndpoint{}, model.NewError(model.CodeUnavailable, "内核未运行")
	}
	return m.proc.view.Endpoint, nil
}

// current 当前进程(启动中、运行中或停止中),没有则为 nil。
func (m *Manager) current() *runningKernel {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.proc
}

// hasExited 进程是否已经退出(守护还没来得及处理)。
func hasExited(rk *runningKernel) bool {
	select {
	case <-rk.p.Done():
		return true
	default:
		return false
	}
}

// setState 改状态并发布状态事件。
func (m *Manager) setState(s model.KernelState) {
	m.mu.Lock()
	m.state = s
	m.mu.Unlock()
	m.publishState()
}

// takeOver 手动操作(或下发触发的重新部署)开始:作废等待中的自动重启,清零崩溃计数。调用方持有 opMu。
func (m *Manager) takeOver() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.epoch++
	if m.backoffCancel != nil {
		m.backoffCancel()
		m.backoffCancel = nil
	}
	m.crash = crashState{}
	m.dirty = false
}

// ownPID 登记 / 注销面板自己起的临时内核,冲突检测时排除。
func (m *Manager) ownPID(pid int, add bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if add {
		m.ownPIDs[pid] = true
	} else {
		delete(m.ownPIDs, pid)
	}
}

// excludedPIDs 冲突检测时排除的进程:面板自己和它起的内核。
func (m *Manager) excludedPIDs() []int {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []int{os.Getpid()}
	if m.proc != nil {
		out = append(out, m.proc.pid)
	}
	for pid := range m.ownPIDs {
		out = append(out, pid)
	}
	return out
}

func (m *Manager) path(name string) string {
	return filepath.Join(m.paths.KernelDir, name)
}

// withHub 保证 ctx 里有 Hub(设置存储、生成器所需的其他模块接口都经它取)。
func (m *Manager) withHub(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if ports.HubFrom(ctx) == nil {
		ctx = ports.WithHub(ctx, m.hub)
	}
	return ctx
}

// opContext 内核操作不随请求取消而中断(半途而废会让内核停在不确定的状态),但保留 Hub 等值。
func (m *Manager) opContext(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return m.withHub(context.WithoutCancel(ctx))
}

func (m *Manager) loadDoc(ctx context.Context) (*settings.Document, *model.Error) {
	ctx = m.withHub(ctx)
	st, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return nil, toProcError(err, "")
	}
	doc, err := st.Load(ctx)
	if err != nil {
		return nil, toProcError(err, "读取设置失败")
	}
	return doc, nil
}

// loadDocForDeploy 读设置;内核设置有空着的项时先补齐并落盘(见 completeKernelSettings)。
// 生成要交给内核的配置前用它:备份恢复等写坏的密钥在这里换掉。
func (m *Manager) loadDocForDeploy(ctx context.Context) (*settings.Document, *model.Error) {
	doc, err := m.loadDoc(ctx)
	if err != nil {
		return nil, err
	}
	if _, changed := completeKernelSettings(doc.Kernel); !changed {
		return doc, nil
	}
	return m.repairKernelSettings(ctx)
}

// repairKernelSettings 补齐内核设置里空着的项并落盘,返回写入后的设置。
func (m *Manager) repairKernelSettings(ctx context.Context) (*settings.Document, *model.Error) {
	ctx = m.withHub(ctx)
	st, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return nil, toProcError(err, "")
	}
	doc, err := st.Update(ctx, func(doc *settings.Document) error {
		doc.Kernel, _ = completeKernelSettings(doc.Kernel)
		return nil
	})
	if err != nil {
		return nil, toProcError(err, "补齐内核设置失败")
	}
	m.log.Info("kernel settings completed with defaults")
	return doc, nil
}

// setAutostart 经设置存储改开机自启;值没变时不写。
func (m *Manager) setAutostart(ctx context.Context, enabled bool) *model.Error {
	ctx = m.withHub(ctx)
	st, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return toProcError(err, "")
	}
	if doc, err := st.Load(ctx); err == nil && doc.Kernel.Autostart == enabled {
		return nil
	}
	if _, err := st.Update(ctx, func(doc *settings.Document) error {
		doc.Kernel.Autostart = enabled
		return nil
	}); err != nil {
		return toProcError(err, "保存开机自启失败")
	}
	return nil
}

// checkKernelFile 内核文件要存在且不是目录。
func (m *Manager) checkKernelFile() *model.Error {
	fi, err := os.Stat(m.paths.KernelBin)
	switch {
	case errors.Is(err, fs.ErrNotExist) || (err == nil && fi.IsDir()):
		return model.Errorf(model.CodeUnavailable, "内核文件不存在：%s", m.paths.KernelBin)
	case err != nil:
		return model.Errorf(model.CodeUnavailable, "内核文件无法读取：%s", clipReason(err.Error(), 200))
	}
	return nil
}

// writeAndCheck 把配置写进内核工作目录并用 check 校验。
func (m *Manager) writeAndCheck(ctx context.Context, name string, cfg []byte) *model.Error {
	p := m.path(name)
	if err := writeFileAtomic(p, cfg); err != nil {
		return model.Errorf(model.CodeInternal, "无法写入 %s：%s", name, clipReason(err.Error(), 200))
	}
	if err := m.launcher.Check(ctx, m.paths.KernelBin, p, m.paths.KernelDir); err != nil {
		return toProcError(err, "")
	}
	return nil
}

// toProcError 统一成 *model.Error:原本就是的保留错误码与 detail(prefix 非空时加在消息前),
// 其余按 internal 并带上原文摘要。
func toProcError(err error, prefix string) *model.Error {
	var me *model.Error
	if errors.As(err, &me) {
		if prefix == "" {
			return me
		}
		c := *me
		c.Message = prefix + "：" + me.Message
		return &c
	}
	if prefix == "" {
		prefix = "内部错误"
	}
	return model.Errorf(model.CodeInternal, "%s：%s", prefix, clipReason(err.Error(), procReasonLimit))
}

// reasonOf 错误的给人看的消息(*model.Error 取 Message)。
func reasonOf(err error) string {
	return toProcError(err, "").Message
}

// durationText 给人看的时长,如「2 分钟」「1.5 秒」「200 毫秒」。
func durationText(d time.Duration) string {
	switch {
	case d >= time.Minute && d%time.Minute == 0:
		return fmt.Sprintf("%d 分钟", d/time.Minute)
	case d >= time.Second:
		return fmt.Sprintf("%g 秒", d.Seconds())
	default:
		return fmt.Sprintf("%d 毫秒", d.Milliseconds())
	}
}

// sleepOrDone 等 d,ctx 结束时提前返回其错误。
func sleepOrDone(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
