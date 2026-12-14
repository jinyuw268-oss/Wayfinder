//go:build linux

package kernel

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"syscall"
)

// platformEnv Linux 上只给固定的 PATH。
func platformEnv() []string {
	return []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
}

// setProcAttr 内核自成进程组:不受面板所在终端的信号影响,强制结束时也能连同它的子进程一起结束。
// Pdeathsig 为 SIGTERM:面板意外退出时内核收到 SIGTERM,按正常流程关闭入站、撤掉自己写的路由与防火墙规则后退出,
// 不留孤儿进程,也不留残留规则。
func setProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
}

// runLocked 在锁定的系统线程上启动并等待进程。
//
// Pdeathsig 绑定的是发起 fork 的那个线程,而不是整个面板进程:那个线程一结束,内核就会收到 SIGTERM。
// Go 运行时平时不回收线程,但锁定了线程的 goroutine 不解锁就退出时,运行时会销毁该线程;内核若恰好是从
// 这样的线程 fork 出来的,面板还活着内核就会被误停。所以这里由同一个 goroutine 锁住线程,在其上启动内核
// 并一直等到内核退出:这期间该线程只属于这个 goroutine,不会被别的 goroutine 锁走,也不会被销毁。
func runLocked(cmd *exec.Cmd, started chan<- error, exited func(error)) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := cmd.Start(); err != nil {
		started <- err
		return
	}
	started <- nil
	exited(cmd.Wait())
}

func terminateProcess(p *os.Process) error {
	return ignoreDone(p.Signal(syscall.SIGTERM))
}

// killProcess 先结束整个进程组(内核可能带有子进程),再结束进程本身。
func killProcess(p *os.Process) error {
	_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
	return ignoreDone(p.Kill())
}

// isAddrInUse 绑定失败是否因为地址已被占用。
func isAddrInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE)
}
