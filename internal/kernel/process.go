package kernel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"wayfinder/internal/model"
)

// 内核子命令的用法与上游 cmd/sing-box 一致:run / check 用 -c 指定配置文件、-D 指定工作目录、
// --disable-color 关闭颜色;version 打印版本号、Go 版本、构建标签与 CGO。

const (
	// kernelOutputLimit 每个内核进程保留的最近输出。
	kernelOutputLimit = 64 << 10
	// procReasonLimit 写进错误原因的内核原文上限(字)。
	procReasonLimit = 300

	kernelCheckTimeout   = 30 * time.Second
	kernelVersionTimeout = 10 * time.Second
)

// runSpec 一次 run 子命令。
type runSpec struct {
	Bin string
	// Dir 内核工作目录(-D),也是进程的当前目录。
	Dir string
	// Config 配置文件(-c)。
	Config string
	// Output 汇入内核的 stdout 与 stderr。
	Output io.Writer
}

// kernelProcess 一个运行中的内核进程。
type kernelProcess interface {
	PID() int
	// Done 进程退出后关闭。
	Done() <-chan struct{}
	// ExitErr 退出原因;进程未退出或正常退出时为 nil。
	ExitErr() error
	// Terminate 请进程优雅退出(Linux 上是 SIGTERM)。
	Terminate() error
	// Kill 强制结束进程(Linux 上连同其进程组)。
	Kill() error
}

// kernelLauncher 运行内核的各个子命令;测试里换成假实现。
type kernelLauncher interface {
	// Start 以 run 子命令启动内核;进程的寿命不随任何 context 结束。
	Start(spec runSpec) (kernelProcess, error)
	// Check 以 check 子命令校验配置文件:退出码 0 即通过,否则返回 *model.Error,
	// 原因取 stderr 去掉颜色码后截到 300 字。
	Check(ctx context.Context, bin, file, dir string) error
	// Version 以 version 子命令读版本号与构建信息。
	Version(ctx context.Context, bin string) (kernelVersion, error)
}

// kernelVersion version 子命令读到的信息。
type kernelVersion struct {
	Version string            `json:"version"`
	Build   model.KernelBuild `json:"build"`
}

// execLauncher 用 os/exec 运行真实的内核文件。
type execLauncher struct {
	// prefix 加在子命令之前的参数,只在测试里用来让测试程序冒充内核。
	prefix []string
}

func (l execLauncher) args(sub ...string) []string {
	return append(slices.Clone(l.prefix), sub...)
}

// prepare 补上工作目录、最小环境变量与等待输出管道关闭的时限。
func (l execLauncher) prepare(cmd *exec.Cmd, dir string) *exec.Cmd {
	cmd.Dir = dir
	cmd.Env = kernelEnv(dir)
	cmd.Stdin = nil
	// 内核退出后,输出管道若被遗留的子进程占着,最多再等这么久。
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func (l execLauncher) Start(spec runSpec) (kernelProcess, error) {
	cmd := l.prepare(exec.Command(spec.Bin, l.args("run", "-c", spec.Config, "-D", spec.Dir, "--disable-color")...), spec.Dir)
	cmd.Stdout = spec.Output
	cmd.Stderr = spec.Output
	setProcAttr(cmd)
	p := &execProcess{done: make(chan struct{})}
	started := make(chan error, 1)
	go runLocked(cmd, started, func(err error) {
		p.err = err
		close(p.done)
	})
	if err := <-started; err != nil {
		return nil, err
	}
	p.proc = cmd.Process
	return p, nil
}

func (l execLauncher) Check(ctx context.Context, bin, file, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, kernelCheckTimeout)
	defer cancel()
	cmd := l.prepare(exec.CommandContext(ctx, bin, l.args("check", "-c", file, "-D", dir, "--disable-color")...), dir)
	stderr := newRingBuffer(16 << 10)
	cmd.Stdout = io.Discard
	cmd.Stderr = stderr
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return model.NewError(model.CodeTimeout, "内核检查配置超时")
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return model.Errorf(model.CodeUnavailable, "无法运行内核：%s", clipReason(err.Error(), procReasonLimit))
	}
	return model.Errorf(model.CodeBadRequest, "内核配置检查未通过：%s", checkReason(string(stderr.Bytes()), err))
}

func (l execLauncher) Version(ctx context.Context, bin string) (kernelVersion, error) {
	ctx, cancel := context.WithTimeout(ctx, kernelVersionTimeout)
	defer cancel()
	cmd := l.prepare(exec.CommandContext(ctx, bin, l.args("version")...), "")
	stdout := newRingBuffer(16 << 10)
	cmd.Stdout = stdout
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return kernelVersion{}, model.NewError(model.CodeTimeout, "读取内核版本超时")
		}
		return kernelVersion{}, model.Errorf(model.CodeUnavailable, "无法读取内核版本：%s", clipReason(err.Error(), procReasonLimit))
	}
	v := parseVersionOutput(string(stdout.Bytes()))
	if v.Version == "" {
		return kernelVersion{}, model.NewError(model.CodeUnavailable, "无法识别内核版本输出")
	}
	return v, nil
}

// execProcess os/exec 启动的内核进程。
type execProcess struct {
	proc *os.Process
	done chan struct{}
	err  error // 在 done 关闭前写入
}

func (p *execProcess) PID() int              { return p.proc.Pid }
func (p *execProcess) Done() <-chan struct{} { return p.done }
func (p *execProcess) Terminate() error      { return p.signal(terminateProcess) }
func (p *execProcess) Kill() error           { return p.signal(killProcess) }

// signal 进程已经退出时什么都不做(Windows 上 Wait 之后进程句柄已释放,再发信号会报 EINVAL)。
func (p *execProcess) signal(fn func(*os.Process) error) error {
	select {
	case <-p.done:
		return nil
	default:
		return fn(p.proc)
	}
}

func (p *execProcess) ExitErr() error {
	select {
	case <-p.done:
		return p.err
	default:
		return nil
	}
}

// ignoreDone 进程已经结束时发信号的错误不算错误。
func ignoreDone(err error) error {
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}

// kernelEnv 内核进程的环境变量:只给最小集合(PATH、HOME、TZ),不继承面板的其余环境,
// 尤其不带任何代理变量(http_proxy、https_proxy、all_proxy 等)。
func kernelEnv(dir string) []string {
	env := platformEnv()
	if dir != "" {
		env = append(env, "HOME="+dir)
	}
	if tz := os.Getenv("TZ"); tz != "" {
		env = append(env, "TZ="+tz)
	}
	return env
}

var (
	ansiColorRE   = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	kernelLevelRE = regexp.MustCompile(`^(?:TRACE|DEBUG|INFO|WARN|ERROR|FATAL|PANIC)\[\d+\]\s*`)
)

// stripColor 去掉终端颜色码。
func stripColor(s string) string {
	return ansiColorRE.ReplaceAllString(s, "")
}

// checkReason check 不通过的原因:stderr 去掉颜色码与日志级别前缀,多行以「;」连接,截到 300 字;
// stderr 为空时用退出状态。
func checkReason(stderr string, err error) string {
	var parts []string
	for _, line := range strings.Split(stripColor(stderr), "\n") {
		line = strings.TrimSpace(kernelLevelRE.ReplaceAllString(strings.TrimSpace(line), ""))
		if line != "" {
			parts = append(parts, line)
		}
	}
	if len(parts) == 0 {
		return clipReason(err.Error(), procReasonLimit)
	}
	return clipReason(strings.Join(parts, ";"), procReasonLimit)
}

// clipReason 截到 n 个字,超出部分以「…」代替。
func clipReason(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// clipReasonTail 只留最后 n 个字。
func clipReasonTail(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "…" + string(r[len(r)-n+1:])
}

// kernelNames 内核在 version 子命令输出与管理接口 /version 里自称的程序名:本仓库构建的内核自称
// wayfinder-kernel;上游内核自称 sing-box,面板照样能用,只是缺少扩展能力。
var kernelNames = []string{"wayfinder-kernel", "sing-box"}

// parseVersionOutput 读取 version 子命令的输出,形如:
//
//	wayfinder-kernel version 1.14.1-wayfinder.4
//
//	Environment: go1.25.4 linux/amd64
//	Tags: with_gvisor,with_quic,with_clash_api
//	CGO: disabled
//
// 版本行见 cliVersion,别的写法读不出版本号。CGO 关闭即静态构建;没有 CGO 一行时不下结论。
func parseVersionOutput(s string) kernelVersion {
	var v kernelVersion
	cgoKnown := false
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if v.Version == "" {
			if ver, ok := cliVersion(line); ok {
				v.Version = ver
				continue
			}
		}
		switch {
		case strings.HasPrefix(line, "Environment:"):
			if f := strings.Fields(strings.TrimPrefix(line, "Environment:")); len(f) > 0 {
				v.Build.GoVersion = f[0]
			}
		case strings.HasPrefix(line, "Tags:"):
			for _, t := range strings.Split(strings.TrimPrefix(line, "Tags:"), ",") {
				if t = strings.TrimSpace(t); t != "" {
					v.Build.Tags = append(v.Build.Tags, t)
				}
			}
		case strings.HasPrefix(line, "CGO:"):
			v.Build.CGO = strings.TrimSpace(strings.TrimPrefix(line, "CGO:")) == "enabled"
			cgoKnown = true
		}
	}
	v.Build.Static = cgoKnown && !v.Build.CGO
	return v
}

// cliVersion 从 version 子命令的版本行取版本号,版本行是「<程序名> version <版本号>」,
// 如 "wayfinder-kernel version 1.14.1-wayfinder.4"、"sing-box version 1.14.1"。
func cliVersion(line string) (string, bool) {
	return versionAfterName(line, " version ")
}

// apiVersion 从管理接口 /version 的版本串取版本号,版本串是「<程序名> <版本号>」,
// 如 "wayfinder-kernel 1.14.1-wayfinder.4"、"sing-box 1.14.1"。同一个内核与 cliVersion 取到的相同。
func apiVersion(s string) (string, bool) {
	return versionAfterName(strings.TrimSpace(s), " ")
}

// versionAfterName s 是 kernelNames 中的程序名、sep 与一个不含空白的版本号时返回该版本号。
func versionAfterName(s, sep string) (string, bool) {
	for _, name := range kernelNames {
		if ver, ok := strings.CutPrefix(s, name+sep); ok {
			if ver == "" || strings.ContainsFunc(ver, unicode.IsSpace) {
				return "", false
			}
			return ver, true
		}
	}
	return "", false
}

// ringBuffer 只保留最近写入的若干字节,并发安全。
type ringBuffer struct {
	mu   sync.Mutex
	data []byte
	pos  int
	full bool
}

func newRingBuffer(n int) *ringBuffer {
	return &ringBuffer{data: make([]byte, n)}
}

func (r *ringBuffer) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n, size := len(p), len(r.data)
	if n >= size {
		copy(r.data, p[n-size:])
		r.pos, r.full = 0, true
		return n, nil
	}
	k := copy(r.data[r.pos:], p)
	switch {
	case k < n:
		copy(r.data, p[k:])
		r.pos, r.full = n-k, true
	case r.pos+k == size:
		r.pos, r.full = 0, true
	default:
		r.pos += k
	}
	return n, nil
}

// snapshot 按写入顺序返回保留的内容;wrapped 为 true 表示更早的内容已被覆盖。
func (r *ringBuffer) snapshot() (data []byte, wrapped bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.full {
		return slices.Clone(r.data[:r.pos]), false
	}
	out := make([]byte, 0, len(r.data))
	out = append(out, r.data[r.pos:]...)
	return append(out, r.data[:r.pos]...), true
}

// Bytes 按写入顺序返回保留的内容。
func (r *ringBuffer) Bytes() []byte {
	b, _ := r.snapshot()
	return b
}

// tail 最近 n 行非空输出(去掉颜色码),以「 | 」连接,只留最后 300 字。
func (r *ringBuffer) tail(n int) string {
	data, wrapped := r.snapshot()
	lines := strings.Split(stripColor(string(data)), "\n")
	if wrapped && len(lines) > 1 {
		lines = lines[1:] // 第一行可能只剩半截
	}
	var keep []string
	for i := len(lines) - 1; i >= 0 && len(keep) < n; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			keep = append(keep, l)
		}
	}
	if len(keep) == 0 {
		return "没有输出"
	}
	slices.Reverse(keep)
	return clipReasonTail(strings.Join(keep, " | "), procReasonLimit)
}

// lineLogger 把内核输出按行写进面板日志(debug 级)。
type lineLogger struct {
	log *slog.Logger
	mu  sync.Mutex
	buf []byte
}

func (w *lineLogger) Write(p []byte) (int, error) {
	if !w.log.Enabled(context.Background(), slog.LevelDebug) {
		return len(p), nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	rest := w.buf
	for {
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			break
		}
		w.emit(rest[:i])
		rest = rest[i+1:]
	}
	if len(rest) > 4<<10 { // 不换行的超长输出也照样记下
		w.emit(rest)
		rest = nil
	}
	w.buf = append(w.buf[:0], rest...)
	return len(p), nil
}

func (w *lineLogger) emit(line []byte) {
	if s := strings.TrimSpace(stripColor(string(line))); s != "" {
		w.log.Debug("kernel output", "line", s)
	}
}
