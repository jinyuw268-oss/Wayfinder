package migrate

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// defaultDataDir 面板 --data 的缺省值(与 cmd/wayfinder 一致)。
const defaultDataDir = "/opt/wayfinder/data"

// busyPanel 在 Linux 上查 /proc:有 wayfinder serve 进程正用 dataDir 作数据目录时返回它的进程号;
// 其他系统不查,返回 0。
func busyPanel(dataDir string) (int, error) {
	if runtime.GOOS != "linux" {
		return 0, nil
	}
	return scanProc("/proc", dataDir, os.Getpid())
}

// scanProc 在 root(/proc 或测试里的同构目录)下找使用 dataDir 的面板服务进程,跳过进程 self。
// 读不了的进程(已退出、权限不足)跳过。
func scanProc(root, dataDir string, self int) (int, error) {
	target, err := filepath.Abs(dataDir)
	if err != nil {
		return 0, err
	}
	targetInfo, _ := os.Stat(target)
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0, err
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 || pid == self || !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		raw, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if err != nil || len(raw) == 0 {
			continue
		}
		argv := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
		if !isPanelBinary(dir, argv[0]) {
			continue
		}
		data, serve := serveDataDir(argv[1:])
		if !serve {
			continue
		}
		if data == "" {
			data = environValue(dir, "WAYFINDER_DATA")
		}
		if data == "" {
			data = defaultDataDir
		}
		if !filepath.IsAbs(data) {
			cwd, err := os.Readlink(filepath.Join(dir, "cwd"))
			if err != nil {
				continue
			}
			data = filepath.Join(cwd, data)
		}
		if samePath(data, target, targetInfo) {
			return pid, nil
		}
	}
	return 0, nil
}

// isPanelBinary 进程是不是本面板:argv[0] 或 /proc/<pid>/exe 指向的文件名为 wayfinder。
func isPanelBinary(dir, argv0 string) bool {
	if filepath.Base(argv0) == "wayfinder" {
		return true
	}
	exe, err := os.Readlink(filepath.Join(dir, "exe"))
	return err == nil && filepath.Base(strings.TrimSuffix(exe, " (deleted)")) == "wayfinder"
}

// serveDataDir 按 cmd/wayfinder 的规则看参数:第一个参数不以 - 开头时是子命令名,否则为 serve;
// 是 serve 时取 --data 的值(没有给出时为空串)。
func serveDataDir(args []string) (data string, serve bool) {
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		if args[0] != "serve" {
			return "", false
		}
		args = args[1:]
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" || !strings.HasPrefix(a, "-") {
			break
		}
		name := strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-")
		if k, v, ok := strings.Cut(name, "="); ok {
			if k == "data" {
				data = v
			}
			continue
		}
		if i+1 < len(args) {
			if name == "data" {
				data = args[i+1]
			}
			i++
		}
	}
	return data, true
}

// environValue 从 /proc/<pid>/environ 取环境变量。
func environValue(dir, key string) string {
	raw, err := os.ReadFile(filepath.Join(dir, "environ"))
	if err != nil {
		return ""
	}
	for _, kv := range strings.Split(string(raw), "\x00") {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v
		}
	}
	return ""
}

func samePath(a, b string, bInfo os.FileInfo) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	if bInfo == nil {
		return false
	}
	aInfo, err := os.Stat(a)
	return err == nil && os.SameFile(aInfo, bInfo)
}
