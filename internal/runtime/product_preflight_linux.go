//go:build linux

package runtime

import (
	"context"
	json "encoding/json/v2"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

type ownerPreflight struct {
	active    atomic.Bool
	version   func(context.Context) string
	checkKeys func(context.Context) bool
}

type ownerPreflightResult struct {
	CheckedAt  string `json:"checkedAt"`
	Version    string `json:"connectorVersion,omitempty"`
	PublicKeys string `json:"publicKeys"`
}

func (p *ownerPreflight) run(ctx context.Context) ownerPreflightResult {
	out := ownerPreflightResult{CheckedAt: ownerStamp(time.Now()), PublicKeys: "unknown"}
	if p == nil || ctx.Err() != nil {
		return out
	}
	if !p.active.CompareAndSwap(false, true) {
		out.PublicKeys = "busy"
		return out
	}
	defer p.active.Store(false)
	if p.version != nil {
		out.Version = p.version(ctx)
	}
	if p.checkKeys != nil && ctx.Err() == nil {
		out.PublicKeys = "unavailable"
		if p.checkKeys(ctx) {
			out.PublicKeys = "reachable"
		}
	}
	out.CheckedAt = ownerStamp(time.Now())
	return out
}

var connectorVersionLine = regexp.MustCompile(`^cloudflared version ([0-9]{4}\.[0-9]{1,2}\.[0-9]{1,6})(?: \(built [ -~]{1,96}\))?$`)

type versionOutput []byte

func (v *versionOutput) Write(p []byte) (int, error) {
	if len(*v)+len(p) > 192 {
		return 0, io.ErrShortWrite
	}
	*v = append(*v, p...)
	return len(p), nil
}

func parseConnectorVersion(b []byte) string {
	if len(b) > 192 {
		return ""
	}
	m := connectorVersionLine.FindStringSubmatch(strings.TrimSuffix(string(b), "\n"))
	if len(m) != 2 {
		return ""
	}
	return m[1]
}

// Inspect only the fixed root-owned installation. Pin the executable by
// descriptor and drop user, group and inherited environment before execution.
func installedConnectorVersion(ctx context.Context) string {
	return connectorVersionIn(ctx, "/usr/bin")
}

func connectorVersionIn(ctx context.Context, directory string) string {
	dir, err := openStrictWriteOwnerDirectory(directory, false)
	if err != nil {
		return ""
	}
	defer unix.Close(dir)
	fd, err := unix.Openat(dir, "cloudflared", unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return ""
	}
	file := os.NewFile(uintptr(fd), "cloudflared")
	defer file.Close()
	var st unix.Stat_t
	var magic [4]byte
	if unix.Fstat(fd, &st) != nil || st.Uid != 0 || st.Nlink != 1 || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Mode&07777 != 0755 {
		return ""
	}
	if _, err = file.ReadAt(magic[:], 0); err != nil || string(magic[:]) != "\x7fELF" {
		return ""
	}
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probe, "/proc/self/fd/3", "--version")
	cmd.ExtraFiles = []*os.File{file}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534}}
	cmd.Env = []string{"HOME=/nonexistent", "LANG=C"}
	cmd.Dir = "/"
	var line versionOutput
	cmd.Stdout = &line
	cmd.WaitDelay = 250 * time.Millisecond
	if cmd.Run() != nil || probe.Err() != nil {
		return ""
	}
	return parseConnectorVersion(line)
}

// The packaged service starts with exactly 'serve --listen :PORT'. Never
// probe a URL, host or port supplied by a browser.
func ownerPanelPort(args []string) int {
	if len(args) < 3 || args[0] != "serve" || args[1] != "--listen" {
		return 0
	}
	host, port, e := net.SplitHostPort(args[2])
	n, err := strconv.Atoi(port)
	if e != nil || err != nil || host != "" && host != "127.0.0.1" || n < 1 || n > 65535 || strconv.Itoa(n) != port {
		return 0
	}
	return n
}

func ownerPanelHealth(ctx context.Context, port int) string {
	if port < 1 || port > 65535 {
		return "unknown"
	}
	client := &http.Client{Timeout: 500 * time.Millisecond, Transport: &http.Transport{DisableKeepAlives: true, DisableCompression: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(port)+apiregistry.BasePath+"/health", nil)
	if e != nil {
		return "unknown"
	}
	resp, e := client.Do(req)
	if e != nil {
		return "unavailable"
	}
	defer resp.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 129))
	var health model.Health
	if e != nil || len(raw) > 128 || resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &health, json.RejectUnknownMembers(true)) != nil || !health.OK || ctx.Err() != nil {
		return "unavailable"
	}
	return "responding"
}

func ownerKernelHealth(ctx context.Context) string {
	k, e := ports.Use[ports.KernelController](ctx)
	if e != nil {
		return "unknown"
	}
	c, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	s, e := k.Status(c)
	if e != nil || c.Err() != nil {
		return "unknown"
	}
	if s.State == model.KernelRunning && s.TransparentProxy.Effective == model.TProxyAutoRedirect &&
		!slices.Contains(s.Capabilities, model.CapExactUID) {
		return "missingExactUID"
	}
	switch s.State {
	case model.KernelRunning, model.KernelStopped, model.KernelStarting, model.KernelStopping, model.KernelFailed:
		return string(s.State)
	}
	return "unknown"
}
