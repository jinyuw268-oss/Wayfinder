package dns

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/tproxy"
)

// markCleared 记下清空放行集的时刻(tproxy 导出的 MarkDirectAnswerCleared);测试可替换。
var markCleared = tproxy.MarkDirectAnswerCleared

// recordClear 记下这一次清空的时刻:之后生成的 tun 入站 direct_answer.key 随之改变,内核没在运行、或没有处理清空
// 通知时,下次按新配置启动也不按旧存档恢复放行集。记不下时返回写进 Errors 的原因,否则返回空串。
func recordClear(paths ports.Paths, now time.Time) string {
	if _, err := markCleared(paths, now); err != nil {
		return "记下清空时间失败，内核下次启动时可能按旧存档恢复放行集：" + err.Error()
	}
	return ""
}

// 内核维护的直连应答放行集(nft 表 inet wayfinder 里的两个集合);面板只请求内核清空它们,自己只读、不改 nft。
// 契约见 doc.go。
const (
	directAnswerTable = "wayfinder"
	directAnswerSet4  = "direct_answer4"
	directAnswerSet6  = "direct_answer6"
)

// 通知内核之后核对放行集的时限与间隔(测试里改短)。
var (
	flushConfirmWait = 2 * time.Second
	flushConfirmPoll = 100 * time.Millisecond
)

// errSetMissing 表 inet wayfinder 里没有这个集合:内核没有建立放行集(生效方式不是 auto_redirect、tun 入站没带
// direct_answer,或内核跑的是直连兜底)。
var errSetMissing = errors.New("nft 表 inet " + directAnswerTable + " 里没有这个集合")

// setSource 只读地查看放行集(Linux 实现经 nft 读取,见 directanswer_linux.go;测试用假实现)。
type setSource interface {
	// members 返回集合 name 当前的元素,写法相同即同一元素;集合不存在时返回 errSetMissing。
	members(name string) ([]string, error)
}

// setRead 一次读取集合的结果。
type setRead struct {
	members []string
	err     error
}

// daSignal 要发给某进程的信号;具体信号编号由各平台实现映射。
type daSignal int

const (
	// sigFlushDirectAnswer 通知内核清空它写入的放行集(约定 SIGUSR1,只在内核声明 direct_answer 能力时发)。
	sigFlushDirectAnswer daSignal = iota
	// sigReloadResolver 通知 dnsmasq 清空自身缓存,使客户端重新查询(SIGHUP)。
	sigReloadResolver
)

// procEntry 进程表里的一个进程(直连应答清空时据此按特征精确匹配)。
type procEntry struct {
	pid       int
	startTime uint64   // /proc/<pid>/stat 的启动时刻,pid 被复用时会变
	comm      string   // /proc/<pid>/comm
	exe       string   // /proc/<pid>/exe 指向的可执行文件
	cmdline   []string // /proc/<pid>/cmdline 按 NUL 拆分出的参数
}

// procSource 扫描进程表并按 pid 精确发信号(Linux 实现在 directanswer_linux.go;测试用假实现)。
type procSource interface {
	// processes 返回当前进程表,已排除僵尸与正在退出的进程。
	processes() ([]procEntry, error)
	// sendSignal 复核 pid 仍是 e 所述进程后再发 sig;复核不过或发送失败返回错误。
	sendSignal(e procEntry, sig daSignal) error
}

// isKernelProcess 内核进程特征:exe 指向内核可执行文件(kernelExe 已换成真实路径),且参数里有 run 子命令。
func isKernelProcess(e procEntry, kernelExe string) bool {
	return kernelExe != "" && e.exe == kernelExe && len(e.cmdline) > 1 && slices.Contains(e.cmdline[1:], "run")
}

// isDnsmasqProcess dnsmasq 进程特征:comm 与 exe 基名都是 dnsmasq。
func isDnsmasqProcess(e procEntry) bool {
	return e.comm == "dnsmasq" && filepath.Base(e.exe) == "dnsmasq"
}

// kernelExe 把 ports.Paths.KernelBin 换成 /proc/<pid>/exe 会给出的形式(绝对路径、解开符号链接),
// 否则以链接或相对路径给出的内核永远对不上。解不开时用清理后的原路径。
func kernelExe(bin string) string {
	if bin == "" {
		return ""
	}
	if p, err := filepath.EvalSymlinks(bin); err == nil {
		bin = p
	}
	if p, err := filepath.Abs(bin); err == nil {
		return p
	}
	return filepath.Clean(bin)
}

// buildClearResult 清空直连应答放行集并通知相关进程。设置未开或缺能力时如实汇报、什么都不做;
// 否则按进程特征精确找进程:通知内核清空放行集,经 sets 只读地核对两个集合确已清空(见 confirmFlush)才记入
// Flushed,再通知各 dnsmasq 清空缓存。每一步的结果分别记入 Flushed / Signaled / Errors,一步失败不影响其余步骤;
// 绝不按名字模糊批量发信号。kernel 为内核可执行文件的真实路径(见 kernelExe)。
func buildClearResult(enabled bool, capProblem, kernel string, src procSource, sets setSource) model.DirectAnswerClearResult {
	res := model.DirectAnswerClearResult{Enabled: enabled}
	if !enabled {
		return res
	}
	if capProblem != "" {
		res.Errors = append(res.Errors, capProblem)
		return res
	}
	procs, err := src.processes()
	if err != nil {
		res.Errors = append(res.Errors, "读取进程表失败："+err.Error())
		return res
	}

	kernelName := filepath.Base(kernel)
	if kernelName == "" || kernelName == "." || kernelName == string(filepath.Separator) {
		kernelName = "kernel"
	}
	kernelFound, kernelSignaled := false, false
	var before map[string]setRead
	for _, p := range procs {
		if !isKernelProcess(p, kernel) {
			continue
		}
		if !kernelFound {
			before = readSets(sets) // 通知之前的元素:之后据此判断清空前的地址是否都已不在
		}
		kernelFound = true
		if err := src.sendSignal(p, sigFlushDirectAnswer); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("通知内核 %s[%d] 清空放行集失败：%v", kernelName, p.pid, err))
			continue
		}
		res.Signaled = append(res.Signaled, fmt.Sprintf("%s[%d]", kernelName, p.pid))
		kernelSignaled = true
	}
	if kernelSignaled {
		flushed, problems := confirmFlush(sets, before)
		res.Flushed = append(res.Flushed, flushed...)
		res.Errors = append(res.Errors, problems...)
	}
	if !kernelFound {
		res.Errors = append(res.Errors, "没有找到运行中的内核进程，放行集未清空")
	}

	for _, p := range procs {
		if !isDnsmasqProcess(p) {
			continue
		}
		if err := src.sendSignal(p, sigReloadResolver); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("通知 dnsmasq[%d] 清空缓存失败：%v", p.pid, err))
			continue
		}
		res.Signaled = append(res.Signaled, fmt.Sprintf("dnsmasq[%d]", p.pid))
	}
	return res
}

// readSets 读两个放行集的当前元素。
func readSets(sets setSource) map[string]setRead {
	out := map[string]setRead{}
	for _, name := range []string{directAnswerSet4, directAnswerSet6} {
		m, err := sets.members(name)
		out[name] = setRead{members: m, err: err}
	}
	return out
}

// confirmFlush 通知内核之后只读地核对两个放行集:时限(flushConfirmWait)内某一次读到「通知之前就在的地址一个都不剩」,
// 该集合即算已清空,记入 flushed。清空之后新的直连应答写进来的地址照常保留,不影响结论;通知之前没读到集合时,
// 要读到空集合才算。到时限仍有旧地址或读不到集合的,原因写进 problems(未确认),不报成已清空。
func confirmFlush(sets setSource, before map[string]setRead) (flushed, problems []string) {
	names := []string{directAnswerSet4, directAnswerSet6}
	done := map[string]bool{}
	last := map[string]setRead{}
	left := map[string]int{}
	deadline := time.Now().Add(flushConfirmWait)
	for {
		pending := 0
		for _, name := range names {
			if done[name] {
				continue
			}
			cur := setRead{}
			cur.members, cur.err = sets.members(name)
			last[name] = cur
			if cur.err == nil {
				left[name] = remaining(before[name], cur.members)
				if left[name] == 0 {
					done[name] = true
					continue
				}
			}
			pending++
		}
		if pending == 0 || !time.Now().Before(deadline) {
			break
		}
		time.Sleep(flushConfirmPoll)
	}
	for _, name := range names {
		if done[name] {
			flushed = append(flushed, name)
			continue
		}
		var why string
		switch err := last[name].err; {
		case errors.Is(err, errSetMissing):
			why = "内核没有建立放行集（" + err.Error() + "）"
		case err != nil:
			why = "读取集合失败：" + err.Error()
		default:
			why = fmt.Sprintf("通知内核 %g 秒后，集合里仍有 %d 个通知之前写入的地址（内核可能没有处理清空通知）",
				flushConfirmWait.Seconds(), left[name])
		}
		problems = append(problems, fmt.Sprintf("放行集 %s 未确认已清空：%s", name, why))
	}
	return flushed, problems
}

// remaining 现在的元素里还有几个是通知之前就在的;通知之前没读到集合时,现在的元素都算。
func remaining(before setRead, now []string) int {
	if before.err != nil {
		return len(now)
	}
	n := 0
	for _, m := range now {
		if slices.Contains(before.members, m) {
			n++
		}
	}
	return n
}

// nftSetMembers 从 `nft -j list set inet wayfinder <name>` 的输出里取出集合 name 的元素。带超时的集合每个元素写成
// {"elem": {"val": …, "timeout": …, "expires": …}},不带超时的直接是值;取 val 的 JSON 原文(去掉空白)作元素,
// 剩余时间不算在内,同一地址前后两次读到的写法相同。输出里没有这个集合时返回 errSetMissing。
func nftSetMembers(out []byte, name string) ([]string, error) {
	var doc struct {
		Nftables []struct {
			Set *struct {
				Name string            `json:"name"`
				Elem []json.RawMessage `json:"elem"`
			} `json:"set"`
		} `json:"nftables"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		return nil, fmt.Errorf("nft 的输出不是预期的 JSON:%v", err)
	}
	for _, item := range doc.Nftables {
		if item.Set == nil || item.Set.Name != name {
			continue
		}
		members := make([]string, 0, len(item.Set.Elem))
		for _, raw := range item.Set.Elem {
			v := raw
			var timed struct {
				Elem *struct {
					Val json.RawMessage `json:"val"`
				} `json:"elem"`
			}
			if json.Unmarshal(raw, &timed) == nil && timed.Elem != nil && len(timed.Elem.Val) > 0 {
				v = timed.Elem.Val
			}
			var compact bytes.Buffer
			if err := json.Compact(&compact, v); err != nil {
				return nil, fmt.Errorf("nft 的输出里集合元素写法不对：%v", err)
			}
			members = append(members, compact.String())
		}
		return members, nil
	}
	return nil, errSetMissing
}
