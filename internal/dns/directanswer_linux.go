//go:build linux

package dns

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// directAnswerSupported 直连应答清空只在 Linux 旁路由上可用。
const directAnswerSupported = true

func newProcSource() procSource { return procFS{} }

func newSetSource() setSource { return nftSets{} }

// nftCommand 读取放行集用的命令;Linux 测试换成在测试网络命名空间里执行的 nft。
var nftCommand = []string{"nft"}

// nftTimeout 一次读取的最长等待。
const nftTimeout = 5 * time.Second

// nftSets 经 `nft -j list set inet wayfinder <集合>` 只读地列出放行集,不写任何规则。
type nftSets struct{}

func (nftSets) members(name string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), nftTimeout)
	defer cancel()
	args := append(slices.Clone(nftCommand[1:]), "-j", "list", "set", "inet", directAnswerTable, name)
	cmd := exec.CommandContext(ctx, nftCommand[0], args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, errors.New("找不到 nft 命令")
		}
		msg := strings.TrimSpace(stderr.String())
		if strings.HasPrefix(msg, "Error: No such file or directory") {
			return nil, errSetMissing // 表或集合不存在
		}
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i] // nft 的后两行是命令原文与指示位置的 ^^^
		}
		if msg == "" {
			msg = err.Error()
		}
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return nil, fmt.Errorf("nft 未能列出集合：%s", msg)
	}
	return nftSetMembers(stdout.Bytes(), name)
}

// procFS 读 /proc 的进程表实现,用 pidfd 精确发信号。
type procFS struct{}

func (procFS) processes() ([]procEntry, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var out []procEntry
	for _, de := range entries {
		pid, err := strconv.Atoi(de.Name())
		if err != nil {
			continue // 非进程目录
		}
		if e, ok := readProc(pid); ok {
			out = append(out, e)
		}
	}
	return out, nil
}

// readProc 读一个进程的识别信息;进程已不在、是僵尸或正在退出(状态 Z / X)时 ok 为 false。
func readProc(pid int) (procEntry, bool) {
	state, start, ok := readStat(pid)
	if !ok || state == "Z" || state == "X" {
		return procEntry{}, false
	}
	e := procEntry{pid: pid, startTime: start}
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid)); err == nil {
		e.comm = strings.TrimRight(string(b), "\n")
	}
	if exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid)); err == nil {
		e.exe = exe
	}
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid)); err == nil {
		for _, a := range strings.Split(string(b), "\x00") {
			if a != "" {
				e.cmdline = append(e.cmdline, a)
			}
		}
	}
	return e, true
}

// readStat 读 /proc/<pid>/stat 里的进程状态与启动时刻(开机后的时钟滴答数)。comm 在括号里,可能含空格与括号,
// 所以从最后一个 ')' 之后拆分:其后第 1 个字段是状态(总第 3 个),第 20 个是启动时刻(总第 22 个)。
func readStat(pid int) (state string, start uint64, ok bool) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return "", 0, false
	}
	i := bytes.LastIndexByte(b, ')')
	if i < 0 {
		return "", 0, false
	}
	f := strings.Fields(string(b[i+1:]))
	if len(f) < 20 {
		return "", 0, false
	}
	start, err = strconv.ParseUint(f[19], 10, 64)
	if err != nil {
		return "", 0, false
	}
	return f[0], start, true
}

// sendSignal 先用 pidfd_open 固定住 pid 指向的进程,再复核它就是扫描到的那个进程,最后经 pidfd 发信号;
// 内核没有 pidfd(ENOSYS)时复核后用 kill。内核进程只收 SIGUSR1,SIGHUP 只发给 dnsmasq。
func (procFS) sendSignal(e procEntry, sig daSignal) error {
	signum := unix.SIGUSR1
	if sig == sigReloadResolver {
		signum = unix.SIGHUP
	}
	fd, err := unix.PidfdOpen(e.pid, 0)
	if err != nil {
		if errors.Is(err, unix.ENOSYS) {
			if !stillMatches(e) {
				return fmt.Errorf("进程 %d 已不是原来的进程，未发信号", e.pid)
			}
			return unix.Kill(e.pid, signum)
		}
		return err
	}
	defer unix.Close(fd)
	// pidfd 已固定该进程;再复核一次,确认打开之前 pid 没有被别的进程复用。
	if !stillMatches(e) {
		return fmt.Errorf("进程 %d 已不是原来的进程，未发信号", e.pid)
	}
	return unix.PidfdSendSignal(fd, signum, nil, 0)
}

// stillMatches 复核 pid 仍指向扫描到的那个进程:启动时刻与可执行文件、comm、命令行都没变(防 pid 复用)。
func stillMatches(e procEntry) bool {
	cur, ok := readProc(e.pid)
	return ok && cur.startTime == e.startTime && cur.exe == e.exe && cur.comm == e.comm && slices.Equal(cur.cmdline, e.cmdline)
}
