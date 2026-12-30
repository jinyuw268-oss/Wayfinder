package kernel

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

// 内核能力(按 model.KernelCapability 的约定「由版本或接口探测得出」):
//   - 按内核文件指纹(大小 + 修改时间 + SHA-256)缓存在 capabilities.json;
//   - 新内核文件首次使用前:用 check 离线探测 expected_status,再用只含日志与管理接口的最小配置起一个临时内核,
//     经管理接口探测其余能力,合并后写缓存;
//   - 每次真正启动:进程起来时清空客户端的能力集,就绪后实时探测并交给客户端;与缓存不同则更新缓存,
//     差在影响配置的能力上就安排一次重新部署;
//   - 上游内核的扩展能力全部为 false,面板照常工作。

// configCaps 影响生成配置的能力。
var configCaps = []model.KernelCapability{model.CapExpectedStatus, model.CapDirectAnswer, model.CapPassMark, model.CapForceSource, model.CapExactUID}

// capsKeep capabilities.json 最多记几个内核文件。
const capsKeep = 4

// kernelPrint 内核文件指纹。
type kernelPrint struct {
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
	SHA256  string    `json:"sha256"`
}

func (a kernelPrint) same(b kernelPrint) bool {
	return a.Size == b.Size && a.ModTime.Equal(b.ModTime) && a.SHA256 == b.SHA256
}

// capsEntry capabilities.json 里一个内核文件的记录。
type capsEntry struct {
	kernelPrint
	// Online 经管理接口探测到的能力;Offline 用 check 离线探测到的能力(expected_status)。
	Online   []model.KernelCapability `json:"online"`
	Offline  []model.KernelCapability `json:"offline"`
	Version  *kernelVersion           `json:"version,omitempty"`
	ProbedAt time.Time                `json:"probedAt"`
}

func (e capsEntry) caps() []model.KernelCapability {
	return unionCaps(e.Online, e.Offline)
}

// capsFile capabilities.json 的内容。
type capsFile struct {
	Kernels []capsEntry `json:"kernels"`
}

// 离线探测 expected_status 用的最小配置:一个带可接受状态码的 urltest 出站。内核认得这个字段 check 才通过
// (上游内核读取配置时拒绝不认识的字段);plainProbe 是不带该字段的对照,对照都不过说明内核本身不可用。
const (
	plainProbe    = `{"log":{"disabled":true},"outbounds":[{"type":"direct","tag":"direct"},{"type":"urltest","tag":"probe","outbounds":["direct"]}]}`
	expectedProbe = `{"log":{"disabled":true},"outbounds":[{"type":"direct","tag":"direct"},{"type":"urltest","tag":"probe","outbounds":["direct"],"expected_status":"200-299"}]}`
)

// unionCaps 合并并按 model.KernelCapability 的枚举顺序排列(不认识的值丢弃);结果非 nil。
func unionCaps(lists ...[]model.KernelCapability) []model.KernelCapability {
	out := []model.KernelCapability{}
	for _, v := range model.KernelCapability("").EnumValues() {
		c := model.KernelCapability(v)
		for _, l := range lists {
			if slices.Contains(l, c) {
				out = append(out, c)
				break
			}
		}
	}
	return out
}

func sameCaps(a, b []model.KernelCapability) bool {
	return slices.Equal(unionCaps(a), unionCaps(b))
}

// differInConfigCaps 两个能力集在影响配置的能力上是否不同。
func differInConfigCaps(a, b []model.KernelCapability) bool {
	for _, c := range configCaps {
		if slices.Contains(a, c) != slices.Contains(b, c) {
			return true
		}
	}
	return false
}

// fingerprint 内核文件指纹;大小与修改时间没变时沿用上次算的 SHA-256。
func (m *Manager) fingerprint() (kernelPrint, error) {
	fi, err := os.Stat(m.paths.KernelBin)
	if err != nil {
		return kernelPrint{}, err
	}
	m.capsMu.Lock()
	memo := m.printMemo
	m.capsMu.Unlock()
	if memo.SHA256 != "" && memo.Size == fi.Size() && memo.ModTime.Equal(fi.ModTime().UTC()) {
		return memo, nil
	}
	f, err := os.Open(m.paths.KernelBin)
	if err != nil {
		return kernelPrint{}, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return kernelPrint{}, err
	}
	fp := kernelPrint{Size: fi.Size(), ModTime: fi.ModTime().UTC(), SHA256: hex.EncodeToString(h.Sum(nil))}
	m.capsMu.Lock()
	m.printMemo = fp
	m.capsMu.Unlock()
	return fp, nil
}

// readCapsFile 调用方持有 capsMu。读不到或内容不对时按空缓存处理。
func (m *Manager) readCapsFile() capsFile {
	var cf capsFile
	data, err := os.ReadFile(m.path(fileCaps))
	if err != nil {
		return cf
	}
	if err := json.Unmarshal(data, &cf); err != nil {
		m.log.Warn("capability cache unreadable; ignoring it", "err", err)
		return capsFile{}
	}
	return cf
}

func (m *Manager) lookupCaps(fp kernelPrint) (capsEntry, bool) {
	m.capsMu.Lock()
	defer m.capsMu.Unlock()
	for _, e := range m.readCapsFile().Kernels {
		if e.kernelPrint.same(fp) {
			return e, true
		}
	}
	return capsEntry{}, false
}

// storeCaps 写入(或替换同一内核文件的)记录,新的在前,最多留 capsKeep 条。
func (m *Manager) storeCaps(e capsEntry) {
	m.capsMu.Lock()
	defer m.capsMu.Unlock()
	kept := []capsEntry{e}
	for _, old := range m.readCapsFile().Kernels {
		if old.SHA256 != e.SHA256 && len(kept) < capsKeep {
			kept = append(kept, old)
		}
	}
	data, err := json.MarshalIndent(capsFile{Kernels: kept}, "", "  ")
	if err == nil {
		err = writeFileAtomic(m.path(fileCaps), append(data, '\n'))
	}
	if err != nil {
		m.log.Warn("capability cache not written", "err", err)
	}
}

// noteKernel 记下内核文件的版本(非空时)与能力集,供未运行时的 Status 使用。
func (m *Manager) noteKernel(v *kernelVersion, caps []model.KernelCapability) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v != nil {
		c := *v
		m.kver = &c
	}
	m.caps = unionCaps(caps)
}

// capsFor 目标内核文件的能力集:按指纹取缓存;缓存里没有就先探测再写缓存。
// 探测不出来时按没有任何扩展能力处理(不写缓存,下次再试)。
func (m *Manager) capsFor(ctx context.Context) []model.KernelCapability {
	fp, err := m.fingerprint()
	if err != nil {
		m.log.Warn("kernel fingerprint failed; assuming no extensions", "err", err)
		return []model.KernelCapability{}
	}
	if e, ok := m.lookupCaps(fp); ok {
		m.noteKernel(e.Version, e.caps())
		return e.caps()
	}
	e, err := m.probeKernel(ctx, fp)
	if err != nil {
		m.log.Warn("kernel capability probe failed; assuming no extensions", "err", err)
		m.noteKernel(e.Version, nil)
		return []model.KernelCapability{}
	}
	m.storeCaps(e)
	m.noteKernel(e.Version, e.caps())
	return e.caps()
}

// probeKernel 新内核文件的完整探测:版本、离线探测、探测启动。
func (m *Manager) probeKernel(ctx context.Context, fp kernelPrint) (capsEntry, error) {
	e := capsEntry{kernelPrint: fp, ProbedAt: time.Now().UTC()}
	if v, err := m.launcher.Version(ctx, m.paths.KernelBin); err == nil {
		e.Version = &v
	} else {
		m.log.Warn("kernel version unreadable", "err", err)
	}
	offline, err := m.probeOffline(ctx)
	if err != nil {
		return e, err
	}
	online, err := m.probeOnline(ctx)
	if err != nil {
		return e, err
	}
	e.Offline, e.Online = offline, unionCaps(online)
	return e, nil
}

// probeOffline 用 check 探测 expected_status。
func (m *Manager) probeOffline(ctx context.Context) ([]model.KernelCapability, error) {
	file := m.path(fileProbe)
	defer os.Remove(file)
	if err := writeFileAtomic(file, []byte(plainProbe)); err != nil {
		return nil, err
	}
	if err := m.launcher.Check(ctx, m.paths.KernelBin, file, m.paths.KernelDir); err != nil {
		return nil, fmt.Errorf("内核连最小配置都检查不过：%w", err)
	}
	if err := writeFileAtomic(file, []byte(expectedProbe)); err != nil {
		return nil, err
	}
	if err := m.launcher.Check(ctx, m.paths.KernelBin, file, m.paths.KernelDir); err != nil {
		return []model.KernelCapability{}, nil
	}
	return []model.KernelCapability{model.CapExpectedStatus}, nil
}

// probeOnline 探测启动:用只含日志与管理接口的最小配置(回环空闲端口、随机密钥、没有入站)起一个临时内核,
// 等 /version 能答后经管理接口探测能力,随后停掉。
func (m *Manager) probeOnline(ctx context.Context) ([]model.KernelCapability, error) {
	port, err := m.pickPort()
	if err != nil {
		return nil, fmt.Errorf("找不到空闲的回环端口：%w", err)
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	secret := probeSecret()
	cfg, err := json.Marshal(map[string]any{
		"log":          map[string]any{"level": "warn"},
		"experimental": map[string]any{"clash_api": map[string]any{"external_controller": addr, "secret": secret}},
	})
	if err != nil {
		return nil, err
	}
	file := m.path(fileProbe)
	defer os.Remove(file)
	if err := writeFileAtomic(file, cfg); err != nil {
		return nil, err
	}
	out := newRingBuffer(16 << 10)
	p, err := m.launcher.Start(runSpec{Bin: m.paths.KernelBin, Dir: m.paths.KernelDir, Config: file, Output: io.MultiWriter(out, m.kernelLog)})
	if err != nil {
		return nil, fmt.Errorf("探测用的内核无法启动：%w", err)
	}
	m.ownPID(p.PID(), true)
	defer func() {
		m.endProcess(p)
		m.ownPID(p.PID(), false)
	}()
	client := m.newClient(func() (ClashEndpoint, error) { return ClashEndpoint{Addr: addr, Secret: secret}, nil })
	deadline := time.Now().Add(m.t.probeTimeout)
	for {
		vctx, cancel := context.WithTimeout(ctx, m.t.callTimeout)
		_, verr := client.Version(vctx)
		cancel()
		if verr == nil {
			break
		}
		select {
		case <-p.Done():
			return nil, fmt.Errorf("探测用的内核启动后退出：%s", out.tail(3))
		default:
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("探测用的内核在 %s 内没有应答：%s", durationText(m.t.probeTimeout), reasonOf(verr))
		}
		if err := sleepOrDone(ctx, m.t.readyPoll); err != nil {
			return nil, err
		}
	}
	pctx, cancel := context.WithTimeout(ctx, m.t.probeCall)
	defer cancel()
	return client.ProbeCapabilities(pctx)
}

// afterReady 就绪后实时探测能力并交给客户端;与缓存不同则更新缓存,
// 正常配置在影响配置的能力上与生成时不同就安排一次重新部署(连续只安排一次,避免来回重启)。返回当前能力集。
func (m *Manager) afterReady(ctx context.Context, rk *runningKernel) []model.KernelCapability {
	pctx, cancel := context.WithTimeout(ctx, m.t.probeCall)
	live, err := m.clash.ProbeCapabilities(pctx)
	cancel()
	if err != nil {
		m.log.Warn("kernel capability probe failed; keeping the cached set", "err", reasonOf(err))
		caps := unionCaps(rk.genCaps)
		m.clash.SetCapabilities(caps)
		return caps
	}
	live = unionCaps(live)
	var offline []model.KernelCapability
	if fp, ferr := m.fingerprint(); ferr == nil {
		if entry, ok := m.lookupCaps(fp); ok {
			offline = entry.Offline
			if !sameCaps(entry.Online, live) {
				// 只更新已有记录:没有记录说明首次探测没成功,留给下次启动做完整探测。
				m.log.Info("kernel capabilities changed", "cached", entry.caps(), "probed", live)
				entry.Online, entry.ProbedAt = live, time.Now().UTC()
				m.storeCaps(entry)
			}
		}
	}
	merged := unionCaps(live, offline)
	m.clash.SetCapabilities(merged)
	if rk.fallback {
		return merged
	}
	differ := differInConfigCaps(rk.genCaps, merged)
	m.mu.Lock()
	again := differ && m.capsRedeploys < 1
	switch {
	case again:
		m.capsRedeploys++
	case !differ:
		m.capsRedeploys = 0
	}
	m.mu.Unlock()
	switch {
	case again:
		m.log.Info("kernel capabilities differ from the generated config; scheduling a redeploy", "generated", rk.genCaps, "probed", merged)
		go func() {
			_, _ = m.applier.Apply(m.bg, ports.ApplyRequest{Scope: ports.ApplyFull, Reason: "kernel capabilities changed"})
		}()
	case differ:
		m.log.Warn("kernel capabilities still differ from the generated config; not redeploying again", "generated", rk.genCaps, "probed", merged)
	}
	return merged
}

// loadKernelInfo 面板启动时读一次内核版本(缓存里有就不运行内核),供未运行时的 Status 使用。
func (m *Manager) loadKernelInfo(ctx context.Context) {
	fp, err := m.fingerprint()
	if err != nil {
		return
	}
	if e, ok := m.lookupCaps(fp); ok {
		m.noteKernel(e.Version, e.caps())
		if e.Version != nil {
			return
		}
	}
	v, err := m.launcher.Version(ctx, m.paths.KernelBin)
	if err != nil {
		m.log.Warn("kernel version unreadable", "err", err)
		return
	}
	m.mu.Lock()
	m.kver = &v
	m.mu.Unlock()
}

// probeSecret 探测用的一次性密钥。
func probeSecret() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// previewCaps 预览与诊断导出生成配置时依据的能力:跑着正常配置时取当前进程的能力,否则取内核文件缓存的能力。
// 不为此启动探测(探测要起临时内核)。
func (m *Manager) previewCaps() []model.KernelCapability {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rk := m.proc; rk != nil && !rk.fallback {
		if rk.caps != nil {
			return slices.Clone(rk.caps)
		}
		return slices.Clone(rk.genCaps)
	}
	return slices.Clone(m.caps)
}
