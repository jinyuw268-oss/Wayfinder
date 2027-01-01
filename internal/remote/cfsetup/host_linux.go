//go:build linux && !android

package cfsetup

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func supported() bool {
	return os.Geteuid() == 0 && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64")
}

type invokeCLI func(context.Context, string, Config, io.Writer, ...string) error

func login(ctx context.Context, cfg Config, client *http.Client, show func(string)) (grant, string) {
	return deviceLogin(ctx, cfg, client, show, runCLI)
}

func deviceLogin(ctx context.Context, cfg Config, client *http.Client, show func(string), invoke invokeCLI) (grant, string) {
	var disk unix.Statfs_t
	// Keep the transient profile out of persistent storage. Do not install
	// packages, modify OpenWrt configuration or reuse an existing login.
	if !supported() || unix.Statfs("/tmp", &disk) != nil || disk.Type != unix.TMPFS_MAGIC ||
		uint64(disk.Bavail)*uint64(disk.Bsize) < 94<<20 {
		return grant{}, "unavailable"
	}
	w, err := beginWorkspace("/tmp", cfg.UID, cfg.GID)
	if err != nil {
		return grant{}, "unavailable"
	}
	cfg.workspaceLock = w.lock
	dir := filepath.Join(w.parent.Name(), w.name)
	g := grant{close: w.close}
	home := filepath.Join(dir, "home")
	if loadRuntime(ctx, client, dir, runtime.GOARCH) != nil ||
		os.Mkdir(home, 0700) != nil || os.Chown(home, int(cfg.UID), int(cfg.GID)) != nil ||
		os.Chmod(dir, 0711) != nil {
		return g, "unavailable"
	}

	// The official CLI runs only for login and logout. During domain selection
	// and provisioning there is no Node process. Make the helper reap its own
	// credentials even when the administrator cancels the flow.
	g.close = func() bool {
		clean := logout(dir, cfg, invoke)
		return w.close() && clean
	}
	output := &loginOutput{emit: show}
	args := append([]string{"auth", "login", "--device", "--no-browser", "--no-use-keyring", "--scopes"}, strings.Fields(scopes)...)
	authCtx, cancel := context.WithTimeout(ctx, 330*time.Second)
	defer cancel()
	if invoke(authCtx, dir, cfg, output, args...) != nil || output.state != 4 {
		return g, "authorize"
	}
	data, err := profile(dir, cfg)
	defer clear(data)
	if err != nil {
		return g, "authorize"
	}
	token, ok := readGrant(data, time.Now())
	if !ok {
		return g, "account"
	}
	g.token = token
	return g, ""
}

func logout(dir string, cfg Config, invoke invokeCLI) bool {
	data, err := profile(dir, cfg)
	defer clear(data)
	if err == unix.ENOENT {
		return true
	}
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	return invoke(ctx, dir, cfg, io.Discard, "auth", "logout") == nil
}

// Open every component relative to the private, non-writable parent and
// refuse links, devices, pipes, other owners and group/world-readable files.
func profile(dir string, cfg Config) ([]byte, error) {
	fd, err := unix.Open(dir, unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	for _, part := range []string{"home", ".config", "cloudflare", "config", "default.json"} {
		flags := unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_RDONLY | unix.O_NONBLOCK
		if part != "default.json" {
			flags |= unix.O_DIRECTORY
		}
		child, err := unix.Openat(fd, part, flags, 0)
		unix.Close(fd)
		if err != nil {
			return nil, err
		}
		fd = child
	}
	f := os.NewFile(uintptr(fd), "temporary profile")
	defer f.Close()
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Uid != cfg.UID || stat.Gid != cfg.GID ||
		stat.Mode != unix.S_IFREG|0600 || stat.Nlink != 1 || stat.Size <= 0 || stat.Size > 32<<10 {
		return nil, errRejected
	}
	b, err := io.ReadAll(io.LimitReader(f, stat.Size+1))
	if err != nil || int64(len(b)) != stat.Size {
		clear(b)
		return nil, errRejected
	}
	return b, nil
}

func cliCommand(ctx context.Context, dir string, cfg Config, out io.Writer, args ...string) *exec.Cmd {
	home := filepath.Join(dir, "home")
	flags := []string{"--permission", "--no-global-search-paths", "--use-bundled-ca", "--allow-fs-read=" + dir,
		"--allow-fs-write=" + home, filepath.Join(dir, "package/bin/cf")}
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "node"), append(flags, args...)...)
	cmd.Dir = home
	cmd.Env = []string{"HOME=" + home, "XDG_CONFIG_HOME=" + home + "/.config", "XDG_CACHE_HOME=" + home + "/.cache", "TMPDIR=" + home,
		"LD_LIBRARY_PATH=" + dir, "ICU_DATA=" + dir, "NODE_ICU_DATA=" + dir, "NO_COLOR=1", "NODE_NO_WARNINGS=1",
		"CF_DELEGATION=1", "CF_SEND_TELEMETRY=false", "WRANGLER_SEND_METRICS=false", "CLOUDFLARE_AUTH_USE_KEYRING=false"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: cfg.UID, Gid: cfg.GID}, Pdeathsig: syscall.SIGKILL}
	if cfg.workspaceLock != nil {
		cmd.ExtraFiles = []*os.File{cfg.workspaceLock}
	}
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func runCLI(ctx context.Context, dir string, cfg Config, out io.Writer, args ...string) error {
	cmd := cliCommand(ctx, dir, cfg, out, args...)
	// Pdeathsig follows the parent thread, not the whole Go process.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	return cmd.Run()
}
