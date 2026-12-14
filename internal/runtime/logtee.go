package runtime

import (
	"context"
	"io"
	"log"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

// logTee 包装一个 slog.Handler:记录照常交给 next;info 及以上的同时以面板来源写进实时态模块的最近日志
// (并推给日志实时流),属性按 key=value 拼在消息后。
type logTee struct {
	next slog.Handler
	// low 非空时 warn 以下的记录改由它输出,next 只收 warn 及以上(见 NewLogTee);级别门槛仍按 next。
	low slog.Handler
	// sink 取当前的实时态模块实例;取不到时为 nil,只转发。
	sink func() *Service
	// attrs WithAttrs 预先拼好的「 key=value」;prefix WithGroup 累积的分组前缀,如 "a.b."。
	attrs  string
	prefix string
}

// NewLogTee 返回 serve 进程的面板日志处理器:info 及以上的记录以面板来源写进 hub 里实时态模块的最近日志
// (模块未启动时不写);warn 与 error 照常交给 next,debug 与 info 改为写到标准输出,级别门槛仍按 next。
// main 给的 next 是写标准错误的文本 handler,标准输出这一路用同样的文本格式。OpenWrt 的 procd 把服务的
// 标准输出记为 daemon.info、标准错误记为 daemon.err,这样系统日志里只有警告与错误显示为 err。
// 子命令不经这里,日志仍全部写标准错误(标准输出留给命令自己的结果)。
// 默认 logger 已是它包出来的,模块启动时就不再重复安装。
func NewLogTee(next slog.Handler, hub *ports.Hub) slog.Handler {
	return newLogTee(next, os.Stdout, hubSink(hub))
}

// hubSink 取 hub 里当前的实时态模块实例;取不到时为 nil。
func hubSink(hub *ports.Hub) func() *Service {
	return func() *Service {
		s, err := FromHub(hub)
		if err != nil {
			return nil
		}
		return s
	}
}

// newLogTee 见 NewLogTee;low 是 debug 与 info 记录的去处。
func newLogTee(next slog.Handler, low io.Writer, sink func() *Service) *logTee {
	return &logTee{next: next, low: slog.NewTextHandler(low, &slog.HandlerOptions{Level: slog.LevelDebug}), sink: sink}
}

func (t *logTee) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= slog.LevelInfo || t.next.Enabled(ctx, l)
}

func (t *logTee) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= slog.LevelInfo {
		if s := t.sink(); s != nil {
			s.panelLog(t.entry(r))
		}
	}
	if !t.next.Enabled(ctx, r.Level) {
		return nil
	}
	if t.low != nil && r.Level < slog.LevelWarn {
		return t.low.Handle(ctx, r)
	}
	return t.next.Handle(ctx, r)
}

func (t *logTee) WithAttrs(as []slog.Attr) slog.Handler {
	if len(as) == 0 {
		return t
	}
	var b strings.Builder
	b.WriteString(t.attrs)
	for _, a := range as {
		appendAttr(&b, t.prefix, a)
	}
	c := &logTee{next: t.next.WithAttrs(as), sink: t.sink, attrs: b.String(), prefix: t.prefix}
	if t.low != nil {
		c.low = t.low.WithAttrs(as)
	}
	return c
}

func (t *logTee) WithGroup(name string) slog.Handler {
	if name == "" {
		return t
	}
	c := &logTee{next: t.next.WithGroup(name), sink: t.sink, attrs: t.attrs, prefix: t.prefix + name + "."}
	if t.low != nil {
		c.low = t.low.WithGroup(name)
	}
	return c
}

func (t *logTee) entry(r slog.Record) model.LogEntry {
	var b strings.Builder
	b.WriteString(r.Message)
	b.WriteString(t.attrs)
	r.Attrs(func(a slog.Attr) bool {
		appendAttr(&b, t.prefix, a)
		return true
	})
	at := r.Time
	if at.IsZero() {
		at = time.Now()
	}
	return model.LogEntry{Time: at.UTC(), Level: panelLevel(r.Level), Source: model.LogFromPanel, Message: cleanMessage(b.String())}
}

// appendAttr 按 slog 的约定拼一个属性:分组展开为「组.键」,空分组与空键的属性略过。
func appendAttr(b *strings.Builder, prefix string, a slog.Attr) {
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		if a.Key != "" {
			prefix += a.Key + "."
		}
		for _, g := range v.Group() {
			appendAttr(b, prefix, g)
		}
		return
	}
	if a.Key == "" {
		return
	}
	b.WriteByte(' ')
	b.WriteString(prefix)
	b.WriteString(a.Key)
	b.WriteByte('=')
	b.WriteString(attrText(v))
}

func attrText(v slog.Value) string {
	var s string
	if v.Kind() == slog.KindTime {
		s = v.Time().UTC().Format(time.RFC3339Nano)
	} else {
		s = v.String()
	}
	if s == "" || strings.ContainsAny(s, " \t\r\n\"=") {
		return strconv.Quote(s)
	}
	return s
}

func panelLevel(l slog.Level) model.LogLevel {
	switch {
	case l >= slog.LevelError:
		return model.LogError
	case l >= slog.LevelWarn:
		return model.LogWarning
	case l >= slog.LevelInfo:
		return model.LogInfo
	default:
		return model.LogDebug
	}
}

// teeMu 串行化对进程级默认 logger 的安装与恢复。
var teeMu sync.Mutex

// installTee 把 slog 默认 logger 的 handler 包一层。默认 logger 已是 logTee 包出来的(main 装配时用了
// NewLogTee,或另一个实例已装上)时不再包,避免同一条记录写两遍。
func (s *Service) installTee() {
	teeMu.Lock()
	defer teeMu.Unlock()
	if s.teeLogger != nil {
		return
	}
	prev := slog.Default()
	if _, ok := prev.Handler().(*logTee); ok {
		return
	}
	l := slog.New(&logTee{next: prev.Handler(), sink: func() *Service { return s }})
	setDefaultLogger(l)
	s.teeLogger, s.prevLogger = l, prev
}

// uninstallTee 恢复安装前的默认 logger;默认 logger 已被别处换掉时不动它。
func (s *Service) uninstallTee() {
	teeMu.Lock()
	defer teeMu.Unlock()
	if s.teeLogger == nil {
		return
	}
	if slog.Default() == s.teeLogger {
		setDefaultLogger(s.prevLogger)
	}
	s.teeLogger, s.prevLogger = nil, nil
}

// setDefaultLogger 换 slog 默认 logger,同时保持标准库 log 包的输出与标志不变。
// slog.SetDefault 会把 log 包的输出转到新 handler;若被包的是 slog 初始的默认 handler(它经 log 包输出),
// log 包输出就会绕回自己而卡死,所以换完把 log 包的设置放回去。
func setDefaultLogger(l *slog.Logger) {
	w, flags := log.Writer(), log.Flags()
	slog.SetDefault(l)
	log.SetOutput(w)
	log.SetFlags(flags)
}
