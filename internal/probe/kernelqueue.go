package probe

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

// kernelQueueTTL 目标内核的测速队列信息多久重读一次。
const kernelQueueTTL = time.Minute

// kernelQueue 目标内核自己的测速队列(probe_queue 能力,本仓库补丁提供):内核把全部测速排进一个额度为 limit 的
// 队列,后台档最多同时测 limit − 1 个,两次起测至少隔 250 毫秒,排队时间不算进测速超时;组测速把成员逐个排进这个
// 队列,用满额度测完全部成员才回应(kernel/README.md 的 probe_queue 一行)。本面板据此:
//   - 并发额度不超过 limit、后台档不超过 limit − 1(quotaOf):请求到了内核就能起测,不会在内核里排队、
//     把排队时间耗在本面板与内核客户端的截止时间里;
//   - 组测速不另设本面板的截止时间,由内核客户端(internal/kernel)按队列估算的请求时限把关(run);
//   - 组测速在测期间不发起别的测速(admitLocked):内核正用满额度测这个组的成员,别的请求只能在内核里排队。
//
// 内核自己的 urltest 定时测速也排进同一个队列(后台档),本面板看不到它占了几个名额;后台档的请求因此仍可能在内核里
// 排队超时,这时本面板不记结论、保留上一次的结果。
type kernelQueue struct {
	present bool
	// limit /wayfinder/probes 应答里的 limit;0 表示还没读到(这时不另限并发)。
	limit int
	// at 上次读到的时刻;零值表示还没读到。
	at time.Time
}

// noteKernelQueue 按需重读目标内核的测速队列信息:距上次读到不足 kernelQueueTTL 时不读。能力读不到时保留原来的
// 信息;有 probe_queue 能力而读不到 limit 时沿用原来的 limit,下次再读。信息变了就重新派发(额度可能放宽)。
func (s *scheduler) noteKernelQueue(ctx context.Context, clash ports.Clash) {
	s.mu.Lock()
	fresh := !s.kq.at.IsZero() && s.clk.Now().Sub(s.kq.at) < kernelQueueTTL
	s.mu.Unlock()
	if fresh {
		return
	}
	caps, err := clash.Capabilities(ctx)
	if err != nil {
		return
	}
	next := kernelQueue{present: slices.Contains(caps, model.CapProbeQueue)}
	if next.present {
		var st struct {
			Limit int `json:"limit"`
		}
		if raw, err := clash.ProbeQueue(ctx); err == nil && json.Unmarshal(raw, &st) == nil && st.Limit > 0 {
			next.limit = st.Limit
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if next.present && next.limit == 0 {
		next.limit, next.at = s.kq.limit, s.kq.at
	} else {
		next.at = s.clk.Now()
	}
	changed := next.present != s.kq.present || next.limit != s.kq.limit
	s.kq = next
	if changed {
		s.dispatchLocked()
	}
}
