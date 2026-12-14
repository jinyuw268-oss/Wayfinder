package diagnose

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/dns"
	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/routing"
	"wayfinder/internal/settings"
	"wayfinder/internal/tproxy"
)

// service 规则页推算与真实路由诊断。routing / dns / tproxy 的推算函数、模拟终端的系统操作与各项时限都是字段,
// 单元测试用替身构造自己的 service。
type service struct {
	explain      func(context.Context, *kconfig.Input, routing.Target) (routing.Decision, error)
	predictDNS   func(context.Context, *kconfig.Input, routing.Target) (model.DNSStep, error)
	predictEntry func(context.Context, *kconfig.Input, routing.Target, model.DNSStep) (model.EntryStep, error)
	tproxyStatus func(*settings.Document) model.TransparentProxyStatus

	// paths 模块启动时拿到的运行目录;模块未启动时为 nil。
	paths atomic.Pointer[ports.Paths]

	// timeout 一次真实路由诊断的总时限。
	timeout time.Duration
	// pollInterval 访问期间轮询内核连接表的间隔。
	pollInterval time.Duration
	// dnsTimeout 一次域名的 DNS 查询(A / AAAA 合计)的时限。
	dnsTimeout time.Duration
	// accessTimeout 一次 HTTP 访问(拨号到拿到应答头)的时限;比总时限短,超时后仍有时间组装结果。
	accessTimeout time.Duration
	// logSettle 订阅内核日志流后最多等多久再发 DNS 查询(收到第一条消息即不再等)。
	logSettle time.Duration
	// logWait 拿到 DNS 应答后最多再等多久内核的 DNS 日志。
	logWait time.Duration
	// selfDNS 面板自测查询的本机 LAN DNS(通常是 dnsmasq)。
	selfDNS string
	// localAddrs 本机地址:模拟终端用它判断 DHCP 给的网关是不是本机、找改指的目标。
	localAddrs func() []netip.Addr

	// vc 模拟局域网终端的系统操作;vcMu 保证同一时刻只有一个模拟终端诊断。
	vc   vcBackend
	vcMu sync.Mutex
}

func newService() *service {
	return &service{
		explain:       routing.Explain,
		predictDNS:    dns.Predict,
		predictEntry:  tproxy.PredictEntry,
		tproxyStatus:  tproxy.Status,
		timeout:       20 * time.Second,
		pollInterval:  200 * time.Millisecond,
		dnsTimeout:    5 * time.Second,
		accessTimeout: 10 * time.Second,
		logSettle:     300 * time.Millisecond,
		logWait:       1500 * time.Millisecond,
		selfDNS:       "127.0.0.1:53",
		localAddrs:    interfaceAddrs,
		vc:            newVCBackend(),
	}
}

var svc = newService()

func init() {
	apiregistry.Handle(apiregistry.EpRulesLookup, svc.handleLookup)
	apiregistry.Handle(apiregistry.EpRouteDiagnose, svc.handleDiagnose)
	ports.RegisterModule(ports.Module{
		Name:  "diagnose",
		Order: ports.OrderRouting,
		Start: func(ctx context.Context, env *ports.Env) error {
			svc.start(env)
			return nil
		},
	})
}

func (s *service) start(env *ports.Env) {
	p := env.Paths
	s.paths.Store(&p)
}

func (s *service) handleLookup(w http.ResponseWriter, r *http.Request) error {
	var req model.RuleLookupRequest
	if err := apiregistry.DecodeJSON(r, &req); err != nil {
		return err
	}
	tr, err := s.lookup(r.Context(), req.Query, req.Source)
	if err != nil {
		return err
	}
	return apiregistry.OK(w, tr)
}

func (s *service) handleDiagnose(w http.ResponseWriter, r *http.Request) error {
	var req model.DiagnoseRequest
	if err := apiregistry.DecodeJSON(r, &req); err != nil {
		return err
	}
	res, err := s.diagnose(r.Context(), req)
	if err != nil {
		return err
	}
	return apiregistry.OK(w, res)
}

// snapshot 一次推算或诊断用到的输入:设置快照、内核能力与内核管理接口。
type snapshot struct {
	doc   *settings.Document
	in    *kconfig.Input
	clash ports.Clash
	// up 能力探测成功,内核在跑;downErr 是内核不可达时探测返回的错误。
	up      bool
	downErr error
	// fallback 内核正跑着直连兜底配置时改用兜底的原因(KernelStatus:state running 且 Error 不为空);
	// 读不到内核状态时为 nil。
	fallback *model.Error
}

func (s *service) snapshot(ctx context.Context) (*snapshot, error) {
	paths := s.paths.Load()
	if paths == nil {
		return nil, model.NewError(model.CodeUnavailable, "规则页诊断模块未启动")
	}
	store, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return nil, err
	}
	doc, err := store.Load(ctx)
	if err != nil {
		return nil, err
	}
	clash, err := ports.Use[ports.Clash](ctx)
	if err != nil {
		return nil, err
	}
	snap := &snapshot{doc: doc, clash: clash}
	caps, err := clash.Capabilities(ctx)
	switch {
	case err == nil:
		snap.up = true
	case kernelDown(err):
		snap.downErr = err
	default:
		return nil, err
	}
	snap.in = kconfig.NewInput(doc, caps, *paths)
	// 直连兜底时管理接口照常应答,能力探测也成功:另看内核状态,推算才能如实说明透明代理没有生效。
	if kc, err := ports.Use[ports.KernelController](ctx); err == nil {
		if st, err := kc.Status(ctx); err == nil && st.State == model.KernelRunning && st.Error != nil {
			snap.fallback = st.Error
		}
	}
	return snap, nil
}

// kernelDown 报告错误是否表示内核不在跑(管理接口不可达或内核未就绪)。
func kernelDown(err error) bool {
	var e *model.Error
	return errors.As(err, &e) && (e.Code == model.CodeKernelUnreachable || e.Code == model.CodeUnavailable)
}

// notes 按出现顺序收集说明,同一语义码只留第一条。
type notes []model.TraceNote

func (n *notes) add(code model.TraceNoteCode, params map[string]string) {
	for _, x := range *n {
		if x.Code == code {
			return
		}
	}
	*n = append(*n, model.TraceNote{Code: code, Params: params})
}

func interfaceAddrs() []netip.Addr {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p.Addr().Unmap())
		}
	}
	return out
}
