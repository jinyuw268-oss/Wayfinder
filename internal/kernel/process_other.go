//go:build !linux

package kernel

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"syscall"
)

// 面板只在 Linux(OpenWrt)上驱动内核;其他系统只求能编译、能跑单元测试:
// 没有进程组与 Pdeathsig,停止即结束进程。

func platformEnv() []string {
	env := []string{"PATH=" + os.Getenv("PATH")}
	if runtime.GOOS == "windows" {
		if v := os.Getenv("SystemRoot"); v != "" {
			env = append(env, "SystemRoot="+v)
		}
	}
	return env
}

func setProcAttr(*exec.Cmd) {}

func runLocked(cmd *exec.Cmd, started chan<- error, exited func(error)) {
	if err := cmd.Start(); err != nil {
		started <- err
		return
	}
	started <- nil
	exited(cmd.Wait())
}

func terminateProcess(p *os.Process) error {
	return ignoreDone(p.Kill())
}

func killProcess(p *os.Process) error {
	return ignoreDone(p.Kill())
}

// wsaeaddrinuse Windows 的「地址已被占用」错误码。
const wsaeaddrinuse = syscall.Errno(10048)

// isAddrInUse 绑定失败是否因为地址已被占用。
func isAddrInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, wsaeaddrinuse)
}
