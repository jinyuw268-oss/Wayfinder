package diagnose

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"sync"
	"time"

	mdns "github.com/miekg/dns"

	"wayfinder/internal/ports"
)

// logLine 内核日志流的一条消息(字段取内核管理接口原样)。
type logLine struct {
	Type    string `json:"type"`
	Payload string `json:"payload"`
}

// logOutcome 内核 DNS 日志给出的结论。
type logOutcome int

const (
	logNone      logOutcome = iota // 没等到相关日志
	logCacheHit                    // 命中缓存
	logExchanged                   // 向上游发起了查询
)

// classifyDNSLog 读一条内核日志:是不是 domain 的 DNS 应答记录,是命中缓存还是向上游查询。
// 上游文案(dns/client_log.go,订阅者收到的消息前面可能带「[编号 耗时] 标签: 」):
// debug「cached|optimistic|exchanged <域名> <应答码> …」,info「cached|optimistic|exchanged <类型> <域名>. <TTL> IN …」。
// DNS 路由在查缓存之前打的「exchange <问题>」不算结论。
func classifyDNSLog(payload, domain string) logOutcome {
	f := strings.Fields(payload)
	for i := 0; i+1 < len(f); i++ {
		var o logOutcome
		switch f[i] {
		case "cached", "optimistic":
			o = logCacheHit
		case "exchanged":
			o = logExchanged
		default:
			continue
		}
		name := f[i+1]
		if _, isType := mdns.StringToType[name]; isType && i+2 < len(f) {
			name = f[i+2]
		}
		if strings.EqualFold(strings.TrimSuffix(name, "."), domain) {
			return o
		}
		return logNone
	}
	return logNone
}

// dnsLogHunter 订阅内核日志流,找这次 DNS 查询在内核里的应答记录,用来区分命中缓存与向上游查询。
// 只认 arm 之后收到的记录(更早的属于别的查询);第一条结论为准。
type dnsLogHunter struct {
	domain string
	cancel context.CancelFunc
	// ready 收到第一条消息时关闭;found 拿到结论时关闭;done 日志流结束(订阅返回)时关闭。
	ready chan struct{}
	found chan struct{}
	done  chan struct{}

	mu        sync.Mutex
	readyOnce sync.Once
	armed     bool
	outcome   logOutcome
	// err 日志流自己结束(不是被取消)时的原因。
	err error
}

// startLogHunter 订阅日志流,等到收到第一条消息、订阅结束或 settle 到时(订阅建立需要一点时间),
// 然后开始认记录并返回。调用方随后发 DNS 查询,用完调 stop。
func startLogHunter(ctx context.Context, clash ports.Clash, domain string, settle time.Duration) *dnsLogHunter {
	hctx, cancel := context.WithCancel(ctx)
	h := &dnsLogHunter{
		domain: domain,
		cancel: cancel,
		ready:  make(chan struct{}),
		found:  make(chan struct{}),
		done:   make(chan struct{}),
	}
	go h.run(hctx, clash)
	timer := time.NewTimer(settle)
	defer timer.Stop()
	select {
	case <-h.ready:
	case <-h.done:
	case <-timer.C:
	case <-ctx.Done():
	}
	h.mu.Lock()
	h.armed = true
	h.mu.Unlock()
	return h
}

func (h *dnsLogHunter) run(ctx context.Context, clash ports.Clash) {
	defer close(h.done)
	err := clash.Stream(ctx, ports.StreamLogs, url.Values{"level": {"debug"}}, func(raw json.RawMessage) error {
		var line logLine
		if json.Unmarshal(raw, &line) == nil {
			h.consume(line.Payload)
		}
		// 先认完这条再放行:第一条消息一定早于这次查询,不能被当成结论。
		h.readyOnce.Do(func() { close(h.ready) })
		return nil
	})
	if ctx.Err() == nil {
		h.mu.Lock()
		h.err = err
		h.mu.Unlock()
	}
}

func (h *dnsLogHunter) consume(payload string) {
	o := classifyDNSLog(payload, h.domain)
	if o == logNone {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.armed || h.outcome != logNone {
		return
	}
	h.outcome = o
	close(h.found)
}

// wait 等结论,最多 timeout。等不到时第二个返回值是说明参数:日志流出错结束时带 error。
func (h *dnsLogHunter) wait(ctx context.Context, timeout time.Duration) (logOutcome, map[string]string) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-h.found:
	case <-h.done:
	case <-timer.C:
	case <-ctx.Done():
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.outcome == logNone && h.err != nil {
		return logNone, map[string]string{"error": h.err.Error()}
	}
	return h.outcome, nil
}

// stop 取消订阅并等订阅返回(ports.Clash.Stream 在 ctx 取消时返回)。
func (h *dnsLogHunter) stop() {
	h.cancel()
	<-h.done
}
