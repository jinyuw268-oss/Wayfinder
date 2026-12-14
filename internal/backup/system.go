package backup

import (
	"bufio"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// openwrtKeys /etc/openwrt_release 里收集的项 → 诊断键。
var openwrtKeys = map[string]string{
	"DISTRIB_DESCRIPTION": "openwrt.description",
	"DISTRIB_RELEASE":     "openwrt.release",
	"DISTRIB_REVISION":    "openwrt.revision",
	"DISTRIB_TARGET":      "openwrt.target",
	"DISTRIB_ARCH":        "openwrt.arch",
}

// collectSystem 收集系统信息键值。读不到的项跳过,不报错;不收集主机名、MAC、IP。
func collectSystem(dataDir string) map[string]string {
	out := map[string]string{}
	goInfo(out)
	if runtime.GOOS == "linux" {
		linuxInfo(out, "/")
		if dataDir != "" {
			diskInfo(out, dataDir)
		}
	}
	return out
}

// goInfo 各平台都有的项:平台、goroutine 数、Go 运行时内存。
func goInfo(out map[string]string) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	out["go.os"] = runtime.GOOS
	out["go.arch"] = runtime.GOARCH
	out["go.goroutines"] = strconv.Itoa(runtime.NumGoroutine())
	out["go.sysBytes"] = strconv.FormatUint(ms.Sys, 10)
	out["go.heapAllocBytes"] = strconv.FormatUint(ms.HeapAlloc, 10)
}

// linuxInfo 读 Linux 的系统文件;root 为文件系统根(测试里换成样例目录)。
func linuxInfo(out map[string]string, root string) {
	read := func(name string) (string, bool) {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		return string(b), err == nil
	}
	if s, ok := read("etc/openwrt_release"); ok {
		for k, v := range keyValues(s, "=") {
			if key, ok := openwrtKeys[k]; ok && v != "" {
				out[key] = v
			}
		}
	}
	if s, ok := read("proc/sys/kernel/osrelease"); ok {
		if v := strings.TrimSpace(s); v != "" {
			out["linux.release"] = v
		}
	}
	if s, ok := read("proc/meminfo"); ok {
		kv := keyValues(s, ":")
		putKiB(out, "mem.totalBytes", kv["MemTotal"])
		putKiB(out, "mem.availableBytes", kv["MemAvailable"])
	}
	if s, ok := read("proc/uptime"); ok {
		if f := strings.Fields(s); len(f) > 0 {
			whole, _, _ := strings.Cut(f[0], ".")
			if n, err := strconv.Atoi(whole); err == nil && n >= 0 {
				out["host.uptimeSec"] = strconv.Itoa(n)
			}
		}
	}
	if s, ok := read("proc/self/status"); ok {
		putKiB(out, "panel.rssBytes", keyValues(s, ":")["VmRSS"])
	}
}

// keyValues 读「键 分隔符 值」形式的行,值去掉首尾空白与成对的引号。
func keyValues(s, sep string) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(s))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), sep)
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '\'' || v[0] == '"') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		out[strings.TrimSpace(k)] = v
	}
	return out
}

// putKiB 把「12345 kB」形式的值换算成字节数写入;不是这种形式就跳过。
func putKiB(out map[string]string, key, v string) {
	f := strings.Fields(v)
	if len(f) != 2 || !strings.EqualFold(f[1], "kB") {
		return
	}
	n, err := strconv.Atoi(f[0])
	if err != nil || n < 0 {
		return
	}
	out[key] = strconv.FormatInt(int64(n)*1024, 10)
}
