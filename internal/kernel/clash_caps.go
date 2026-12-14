package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

// clashPathCapabilities 内核声明自身能力的扩展接口。
const clashPathCapabilities = "/wayfinder/capabilities"

// errClashStreamStop 读到需要的消息后让 Stream 停下,只在本包内部使用。
var errClashStreamStop = errors.New("kernel: stream stopped by reader")

// Capabilities 内核能力:SetCapabilities 写入过就返回其副本,否则实时探测一次并记下。
//
// 还没写入能力时,同一代(两次 SetCapabilities 之间)同时到达的调用共用一次探测。探测不随某一个调用方取消,
// 各调用方只按自己的 ctx 停止等待;探测期间被 SetCapabilities 改写过时,结果照常交给等待者,但不记下。
func (c *ClashClient) Capabilities(ctx context.Context) ([]model.KernelCapability, error) {
	caps, gen, ok := c.cachedCaps()
	if ok {
		return caps, nil
	}
	ch := c.capsFlight.DoChan(strconv.FormatUint(gen, 10), func() (any, error) {
		if got, _, ok := c.cachedCaps(); ok { // 上一次合并的探测刚记下结果,或刚被写入
			return got, nil
		}
		probed, err := c.ProbeCapabilities(context.WithoutCancel(ctx))
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		if !c.capsSet && c.capsGen == gen {
			c.caps, c.capsSet = slices.Clone(probed), true
		}
		c.mu.Unlock()
		return probed, nil
	})
	select {
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
		return slices.Clone(res.Val.([]model.KernelCapability)), nil
	case <-ctx.Done():
		return nil, clashStopped(ctx)
	}
}

// cachedCaps 已写入的能力集副本;没有写入时 ok 为 false。gen 是当前的代。
func (c *ClashClient) cachedCaps() (caps []model.KernelCapability, gen uint64, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.capsSet {
		return slices.Clone(c.caps), c.capsGen, true
	}
	return nil, c.capsGen, false
}

// SetCapabilities 写入能力集(复制保存);传 nil 清空,下次 Capabilities 重新探测。
func (c *ClashClient) SetCapabilities(caps []model.KernelCapability) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.capsGen++
	if caps == nil {
		c.caps, c.capsSet = nil, false
		return
	}
	c.caps, c.capsSet = slices.Clone(caps), true
}

// has 报告内核是否具备某能力(经 Capabilities,可能触发一次探测)。
func (c *ClashClient) has(ctx context.Context, want model.KernelCapability) (bool, error) {
	caps, err := c.Capabilities(ctx)
	if err != nil {
		return false, err
	}
	return slices.Contains(caps, want), nil
}

// require 内核缺少某能力时返回 not_supported。
func (c *ClashClient) require(ctx context.Context, want model.KernelCapability, msg string) error {
	ok, err := c.has(ctx, want)
	if err != nil {
		return err
	}
	if !ok {
		return model.NewError(model.CodeNotSupported, msg)
	}
	return nil
}

// ProbeCapabilities 按能力探测协议实时探测,不读也不写缓存:
//  1. GET /wayfinder/capabilities 回 2xx 时以声明为准:应答是 JSON 字符串数组(如 ["expected_status","probe_queue"],
//     一项都没有时为 []),不认识的值忽略;不是字符串数组时按应答无法识别处理;
//  2. 回 404 时逐项探测:GET /wayfinder/outbounds 不是 404 即能运行中替换出站,GET /wayfinder/probes 回 2xx
//     即有测速排队,/memory 实时流的第一条消息带 rss 即有常驻内存统计;其余能力只认声明。
//
// 上游内核得到空集合(不是 nil)。密钥不匹配等其他非 2xx 返回 kernel_rejected。
func (c *ClashClient) ProbeCapabilities(ctx context.Context) ([]model.KernelCapability, error) {
	ep, reply, err := c.send(ctx, clashGet(clashPathCapabilities))
	if err != nil {
		return nil, err
	}
	switch {
	case clashIs2xx(reply.status):
		var decl []string
		if json.Unmarshal(reply.body, &decl) != nil || decl == nil {
			return nil, clashUnrecognized(clashPathCapabilities)
		}
		found := map[model.KernelCapability]bool{}
		for _, s := range decl {
			found[model.KernelCapability(s)] = true
		}
		return clashOrderedCaps(found), nil
	case reply.status != http.StatusNotFound:
		return nil, clashRejected(ep, reply)
	}

	found := map[model.KernelCapability]bool{}
	ep, reply, err = c.send(ctx, clashGet("/wayfinder/outbounds"))
	if err != nil {
		return nil, err
	}
	if reply.status == http.StatusUnauthorized {
		return nil, clashRejected(ep, reply)
	}
	found[model.CapHotReplaceOutbounds] = reply.status != http.StatusNotFound

	ep, reply, err = c.send(ctx, clashGet("/wayfinder/probes"))
	if err != nil {
		return nil, err
	}
	if reply.status == http.StatusUnauthorized {
		return nil, clashRejected(ep, reply)
	}
	found[model.CapProbeQueue] = clashIs2xx(reply.status)

	rss, err := c.memoryHasRSS(ctx)
	if err != nil {
		return nil, err
	}
	found[model.CapMemoryRSS] = rss
	return clashOrderedCaps(found), nil
}

// memoryHasRSS 读 /memory 实时流的第一条消息,看是否带 rss 键。
func (c *ClashClient) memoryHasRSS(ctx context.Context) (bool, error) {
	pctx, cancel := context.WithTimeout(ctx, c.probeTimeout)
	defer cancel()
	var first json.RawMessage
	err := c.Stream(pctx, ports.StreamMemory, nil, func(raw json.RawMessage) error {
		first = raw
		return errClashStreamStop
	})
	if err != nil && !errors.Is(err, errClashStreamStop) {
		return false, err
	}
	if first == nil { // Stream 只在 ctx 结束时不带消息地返回 nil
		if e := clashStopped(ctx); e != nil {
			return false, e
		}
		return false, model.NewError(model.CodeTimeout, "等待内核内存实时流的第一条消息超时")
	}
	var msg map[string]json.RawMessage
	if json.Unmarshal(first, &msg) != nil {
		return false, clashUnrecognized("/memory")
	}
	_, ok := msg["rss"]
	return ok, nil
}

// clashOrderedCaps 按 model.KernelCapability 的取值顺序列出命中的能力;不认识的值自然被忽略。
func clashOrderedCaps(found map[model.KernelCapability]bool) []model.KernelCapability {
	out := []model.KernelCapability{}
	for _, s := range model.KernelCapability("").EnumValues() {
		if found[model.KernelCapability(s)] {
			out = append(out, model.KernelCapability(s))
		}
	}
	return out
}
