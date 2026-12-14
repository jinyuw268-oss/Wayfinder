package runtime

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/buildinfo"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

const (
	defaultLogLimit     = 500
	defaultConnInterval = time.Second
	minConnInterval     = 500 * time.Millisecond
	maxConnInterval     = 10 * time.Second
	maxConnIDLen        = 64
)

func init() {
	m := &module{}
	ports.RegisterModule(ports.Module{Name: "runtime", Order: ports.OrderRuntime, Start: m.start, Stop: m.stop})

	apiregistry.Handle(apiregistry.EpOverview, handleOverview)
	apiregistry.Handle(apiregistry.EpConnectionsList, handleConnectionsList)
	apiregistry.Handle(apiregistry.EpConnectionsClose, handleConnectionsClose)
	apiregistry.Handle(apiregistry.EpConnectionsCloseAll, handleConnectionsCloseAll)
	apiregistry.Handle(apiregistry.EpLogsRecent, handleLogsRecent)
	apiregistry.Handle(apiregistry.EpMemoryGet, handleMemoryGet)

	apiregistry.HandleStream(apiregistry.EpTrafficStream, streamTraffic)
	apiregistry.HandleStream(apiregistry.EpMemoryStream, streamMemory)
	apiregistry.HandleStream(apiregistry.EpConnectionsStream, streamConnections)
	apiregistry.HandleStream(apiregistry.EpLogsStream, streamLogs)
}

func handleOverview(w http.ResponseWriter, r *http.Request) error {
	s, err := use(r.Context())
	if err != nil {
		return err
	}
	ov, err := s.overview(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, ov)
}

// overview 概览:内核状态读不到时整个请求失败;其余各项读不到时把原因写进 Errors,对应字段留空。
// 内核不在运行时流量、内存与连接都没有实时数据,原因一律为「内核未运行」。
func (s *Service) overview(ctx context.Context) (model.OverviewSnapshot, error) {
	kc, err := ports.Use[ports.KernelController](ctx)
	if err != nil {
		return model.OverviewSnapshot{}, err
	}
	st, err := kc.Status(ctx)
	if err != nil {
		return model.OverviewSnapshot{}, err
	}
	ov := model.OverviewSnapshot{
		Kernel:         st,
		PanelUptimeSec: max(int64(time.Since(buildinfo.StartedAt())/time.Second), 0),
	}
	errs := map[string]*model.Error{}
	if st.State != model.KernelRunning {
		errs["traffic"] = errKernelNotRunning
		errs["memory"] = errKernelNotRunning
		errs["connections"] = errKernelNotRunning
	} else {
		now := s.clk.Now()
		if v, _, ok := s.traffic.freshSample(now, sampleFresh); ok {
			ov.Traffic = &v
		} else {
			errs["traffic"] = s.traffic.reason(errNoTraffic)
		}
		if v, _, ok := s.memory.freshSample(now, sampleFresh); ok {
			ov.Memory = &v
		} else {
			errs["memory"] = s.memory.reason(errNoMemory)
		}
		if n, err := s.connectionCount(ctx, now); err != nil {
			errs["connections"] = apiregistry.AsError(err)
		} else {
			ov.Connections = n
		}
	}
	if p, err := ports.Use[ports.Prober](ctx); err != nil {
		errs["probes"] = apiregistry.AsError(err)
	} else if q, err := p.Queue(ctx); err != nil {
		errs["probes"] = apiregistry.AsError(err)
	} else {
		ov.Probes = q
	}
	if len(errs) > 0 {
		ov.Errors = errs
	}
	return ov, nil
}

// connectionCount 连接数:连接表中枢有新快照就用它,否则向内核要一次连接表。
func (s *Service) connectionCount(ctx context.Context, now time.Time) (int, error) {
	if snap, ok := s.freshConnections(now); ok {
		return len(snap.Connections), nil
	}
	clash, err := ports.Use[ports.Clash](ctx)
	if err != nil {
		return 0, err
	}
	c, err := clash.Connections(ctx)
	if err != nil {
		return 0, err
	}
	return len(c.Connections), nil
}

func handleConnectionsList(w http.ResponseWriter, r *http.Request) error {
	s, err := use(r.Context())
	if err != nil {
		return err
	}
	clash, err := ports.Use[ports.Clash](r.Context())
	if err != nil {
		return err
	}
	c, err := clash.Connections(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, connectionsSnapshot(c, s.clk.Now().UTC()))
}

func handleConnectionsClose(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if !validConnID(id) {
		return model.NewError(model.CodeBadRequest, "连接 id 须为 1–64 位的字母、数字或 -")
	}
	if _, err := use(r.Context()); err != nil {
		return err
	}
	clash, err := ports.Use[ports.Clash](r.Context())
	if err != nil {
		return err
	}
	if err := clash.CloseConnection(r.Context(), id); err != nil {
		return err
	}
	return apiregistry.NoContent(w)
}

func handleConnectionsCloseAll(w http.ResponseWriter, r *http.Request) error {
	if _, err := use(r.Context()); err != nil {
		return err
	}
	clash, err := ports.Use[ports.Clash](r.Context())
	if err != nil {
		return err
	}
	if err := clash.CloseAllConnections(r.Context()); err != nil {
		return err
	}
	return apiregistry.NoContent(w)
}

func handleLogsRecent(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	least, err := parseLevel(q.Get("level"))
	if err != nil {
		return err
	}
	limit, err := parseLimit(q.Get("limit"))
	if err != nil {
		return err
	}
	s, err := use(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, s.RecentLogs(least, limit))
}

func handleMemoryGet(w http.ResponseWriter, r *http.Request) error {
	s, err := use(r.Context())
	if err != nil {
		return err
	}
	m, err := s.memoryNow(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, m)
}

func streamTraffic(ctx context.Context, w apiregistry.StreamWriter, _ *http.Request) error {
	s, err := use(ctx)
	if err != nil {
		return err
	}
	return s.stream(ctx, func(ctx context.Context) error { return serveLatest(ctx, s.traffic, w) })
}

func streamMemory(ctx context.Context, w apiregistry.StreamWriter, _ *http.Request) error {
	s, err := use(ctx)
	if err != nil {
		return err
	}
	return s.stream(ctx, func(ctx context.Context) error { return serveLatest(ctx, s.memory, w) })
}

// serveLatest 只保留最新一条的推送:客户端处理不过来时旧样本被新样本覆盖。
func serveLatest[T any](ctx context.Context, f *feed[T], w apiregistry.StreamWriter) error {
	sub := f.subscribe(1, false, nil)
	defer f.unsubscribe(sub)
	return f.serve(ctx, sub, w, nil)
}

func streamConnections(ctx context.Context, w apiregistry.StreamWriter, r *http.Request) error {
	interval, err := parseInterval(r.URL.Query().Get("intervalMs"))
	if err != nil {
		return err
	}
	s, err := use(ctx)
	if err != nil {
		return err
	}
	return s.stream(ctx, func(ctx context.Context) error {
		f, sub := s.subscribeConnections(interval)
		defer s.unsubscribeConnections(interval, f, sub)
		return f.serve(ctx, sub, w, nil)
	})
}

// streamLogs 只推实时日志(内核与面板),不回放最近日志;前端先取 EpLogsRecent 再接流。
func streamLogs(ctx context.Context, w apiregistry.StreamWriter, r *http.Request) error {
	least, err := parseLevel(r.URL.Query().Get("level"))
	if err != nil {
		return err
	}
	s, err := use(ctx)
	if err != nil {
		return err
	}
	return s.stream(ctx, func(ctx context.Context) error {
		sub := s.logs.subscribe(logQueue, true, func(e model.LogEntry) bool { return atLeast(e, least) })
		defer s.logs.unsubscribe(sub)
		return s.logs.serve(ctx, sub, w, s.droppedNotice)
	})
}

// droppedNotice 客户端处理不过来、缓冲溢出时补发的说明。
func (s *Service) droppedNotice(n int) model.LogEntry {
	return model.LogEntry{
		Time:    s.clk.Now().UTC(),
		Level:   model.LogWarning,
		Source:  model.LogFromPanel,
		Message: fmt.Sprintf("日志推送跟不上，本连接丢弃了 %d 条日志", n),
	}
}

// parseLevel 最低级别,缺省 info。
func parseLevel(s string) (model.LogLevel, error) {
	switch l := model.LogLevel(s); l {
	case "":
		return model.LogInfo, nil
	case model.LogDebug, model.LogInfo, model.LogWarning, model.LogError:
		return l, nil
	default:
		return "", model.NewError(model.CodeBadRequest, "level 须为 debug、info、warning 或 error")
	}
}

// parseLimit 条数上限,缺省 defaultLogLimit,允许 1 到缓冲容量。
func parseLimit(s string) (int, error) {
	if s == "" {
		return defaultLogLimit, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > recentLogCap {
		return 0, model.Errorf(model.CodeBadRequest, "limit 须为 1–%d 的整数", recentLogCap)
	}
	return n, nil
}

// parseInterval 连接表快照间隔(毫秒),缺省 1000,允许 500–10000。
func parseInterval(s string) (time.Duration, error) {
	if s == "" {
		return defaultConnInterval, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < minConnInterval.Milliseconds() || n > maxConnInterval.Milliseconds() {
		return 0, model.Errorf(model.CodeBadRequest, "intervalMs 须为 %d–%d 的整数",
			minConnInterval.Milliseconds(), maxConnInterval.Milliseconds())
	}
	return time.Duration(n) * time.Millisecond, nil
}

// validConnID 连接 id:1–64 位,只允许字母、数字与 -。
func validConnID(id string) bool {
	if id == "" || len(id) > maxConnIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}
