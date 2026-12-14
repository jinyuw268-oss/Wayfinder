package kernel

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"wayfinder/internal/model"
)

// conflictServices OpenWrt 上会与本面板抢流量或 DNS 的其他代理工具:各自软件包安装的 init 脚本名
// (/etc/init.d/<名>)。依据各项目公开的软件包内容:
//   - openclash(OpenClash)、passwall 与 passwall2(PassWall)、shadowsocksr(ShadowSocksR Plus+)、
//     bypass(luci-app-bypass)、vssr(luci-app-vssr)、homeproxy(HomeProxy)、nikki(OpenWrt-nikki)、
//     momo(OpenWrt-momo)、fchomo(luci-app-fchomo)、mihomo(单独打包的 mihomo)、clash(luci-app-clash);
//   - v2raya、xray、v2ray、sing-box:OpenWrt 软件源里各自的服务(net/v2raya、net/xray-core、net/v2ray-core、net/sing-box);
//   - dae、daed:ImmortalWrt 软件源里的 net/dae、net/daed。
var conflictServices = []string{
	"openclash", "passwall", "passwall2", "shadowsocksr", "bypass", "vssr", "homeproxy",
	"nikki", "momo", "fchomo", "mihomo", "clash", "v2raya", "xray", "v2ray", "sing-box", "dae", "daed",
}

// conflictProcesses 常见代理内核的进程名(/proc/<pid>/comm,最长 15 字节)。
var conflictProcesses = []string{
	"mihomo", "clash", "clash_meta", "xray", "v2ray", "sing-box", "hysteria", "tuic-client",
	"naive", "trojan", "trojan-go", "ss-redir", "ssr-redir", "dae", "daed",
}

// conflictDetector 冲突检测;测试里换成假实现。
type conflictDetector interface {
	// Detect 列出在运行或开机自启的冲突服务;exclude 为面板自己与它起的内核的 PID。
	Detect(ctx context.Context, exclude []int) ([]model.ConflictService, error)
}

// conflictScanner 查 init 脚本与进程名。根目录与命令执行可注入,测试里用假的 init.d 与 /proc。
type conflictScanner struct {
	// fsys 的根对应 root 这个真实目录(生产为 /)。
	fsys fs.FS
	root string
	// run 执行命令,返回退出码与 stdout。
	run func(ctx context.Context, name string, args ...string) (code int, stdout string, err error)
}

func newConflictScanner() conflictScanner {
	return conflictScanner{fsys: os.DirFS("/"), root: "/", run: runCommand}
}

// Detect 先看 init 脚本:Running 取 `<脚本> running` 的退出码,Enabled 取 `<脚本> enabled` 的退出码;
// 再扫 /proc/*/comm 找常见内核进程名(排除 exclude),与同名服务合并。只列出在运行或开机自启的。
func (s conflictScanner) Detect(ctx context.Context, exclude []int) ([]model.ConflictService, error) {
	out := []model.ConflictService{}
	index := map[string]int{}
	for _, name := range conflictServices {
		fi, err := fs.Stat(s.fsys, "etc/init.d/"+name)
		if err != nil || fi.IsDir() {
			continue
		}
		script := filepath.Join(s.root, "etc", "init.d", name)
		running := s.running(ctx, script)
		enabled := s.enabled(ctx, script)
		if !running && !enabled {
			continue
		}
		index[name] = len(out)
		out = append(out, model.ConflictService{Name: name, Running: running, Enabled: enabled})
	}
	for _, name := range s.processes(exclude) {
		if i, ok := index[name]; ok {
			out[i].Running = true
			continue
		}
		index[name] = len(out)
		out = append(out, model.ConflictService{Name: name, Running: true})
	}
	return out, nil
}

// running procd 服务的 running 动作成功时不输出任何内容;不支持 running 的脚本会退回打印用法且退出码同样为 0,
// 所以有输出即不算在运行(这类工具在跑时由进程扫描发现)。
func (s conflictScanner) running(ctx context.Context, script string) bool {
	code, stdout, err := s.run(ctx, script, "running")
	return err == nil && code == 0 && strings.TrimSpace(stdout) == ""
}

func (s conflictScanner) enabled(ctx context.Context, script string) bool {
	code, _, err := s.run(ctx, script, "enabled")
	return err == nil && code == 0
}

// processes 在运行的常见内核进程名(按 conflictProcesses 的顺序,去重)。
func (s conflictScanner) processes(exclude []int) []string {
	entries, err := fs.ReadDir(s.fsys, "proc")
	if err != nil {
		return nil
	}
	found := map[string]bool{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || slices.Contains(exclude, pid) {
			continue
		}
		comm, err := fs.ReadFile(s.fsys, "proc/"+e.Name()+"/comm")
		if err != nil {
			continue
		}
		if name := strings.TrimSpace(string(comm)); slices.Contains(conflictProcesses, name) {
			found[name] = true
		}
	}
	var out []string
	for _, name := range conflictProcesses {
		if found[name] {
			out = append(out, name)
		}
	}
	return out
}

// runCommand 执行一条命令(最多 5 秒),返回退出码与 stdout;命令无法执行时返回错误。
func runCommand(ctx context.Context, name string, args ...string) (int, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	stdout := newRingBuffer(4 << 10)
	cmd.Stdout = stdout
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return 0, string(stdout.Bytes()), nil
	case errors.As(err, &exitErr) && ctx.Err() == nil:
		return exitErr.ExitCode(), string(stdout.Bytes()), nil
	default:
		return -1, "", err
	}
}

// Conflicts 列出会与本面板冲突的其他代理工具(在运行或开机自启的)。
func (m *Manager) Conflicts(ctx context.Context) ([]model.ConflictService, error) {
	list, err := m.conflicts.Detect(m.withHub(ctx), m.excludedPIDs())
	if err != nil {
		return nil, toProcError(err, "冲突检测失败")
	}
	if list == nil {
		list = []model.ConflictService{}
	}
	return list, nil
}
