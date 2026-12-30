//go:build linux

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"wayfinder/internal/ports"
	dp "wayfinder/internal/strictpolicy/domainpolicy"
	"wayfinder/internal/strictproxy"
)

// Only a real/effective root foreground session on a private, root-owned
// controlling pty can edit. A redirected stdin, argument, file or HTTP client
// cannot grant a session, supply a checkpoint or answer a prompt.
type domainTerminal struct {
	fd      int
	life    context.Context
	cancel  context.CancelFunc
	binding strictproxy.DomainLocalAdministratorBinding
}

func (t *domainTerminal) Done() <-chan struct{} { return t.life.Done() }
func (t *domainTerminal) private() bool {
	if t.life.Err() != nil || os.Getuid() != 0 || os.Geteuid() != 0 {
		return false
	}
	var st unix.Stat_t
	if unix.Fstat(t.fd, &st) != nil || st.Uid != 0 || st.Mode&unix.S_IFMT != unix.S_IFCHR || st.Mode&0077 != 0 {
		return false
	}
	fg, e := unix.IoctlGetInt(t.fd, unix.TIOCGPGRP)
	if e != nil || fg != unix.Getpgrp() {
		return false
	}
	mode, e := unix.IoctlGetTermios(t.fd, unix.TCGETS)
	return e == nil && mode.Lflag&unix.ICANON != 0
}
func (t *domainTerminal) ReadAuthenticatedDomainAdministrator(ctx context.Context) (strictproxy.DomainLocalAdministratorBinding, error) {
	if ctx == nil || ctx.Err() != nil || !t.private() {
		return strictproxy.DomainLocalAdministratorBinding{}, errStrictDomainLocalHost
	}
	return t.binding, nil
}
func newDomainTerminal(ctx context.Context, device string) (*domainTerminal, error) {
	if ctx == nil || ctx.Err() != nil || os.Getuid() != 0 || os.Geteuid() != 0 {
		return nil, errStrictDomainLocalHost
	}
	flags := unix.O_RDWR | unix.O_CLOEXEC | unix.O_NOCTTY | unix.O_NOFOLLOW | unix.O_NONBLOCK
	tty, e := unix.Open("/dev/tty", flags, 0)
	if e != nil {
		return nil, errStrictDomainLocalHost
	}
	defer unix.Close(tty)
	dev, e := unix.IoctlGetInt(tty, unix.TIOCGDEV)
	if e != nil || unix.Major(uint64(dev)) != 136 {
		return nil, errStrictDomainLocalHost
	}
	fd, e := unix.Open(fmt.Sprintf("/dev/pts/%d", unix.Minor(uint64(dev))), flags, 0)
	if e != nil {
		return nil, errStrictDomainLocalHost
	}
	life, cancel := context.WithCancel(ctx)
	t := &domainTerminal{fd: fd, life: life, cancel: cancel}
	t.binding.Device = device
	t.binding.Principal = "local-root"
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || uint64(st.Rdev) != uint64(dev) || !t.private() {
		cancel()
		unix.Close(fd)
		return nil, errStrictDomainLocalHost
	}
	rand.Read(t.binding.Session[:])
	rand.Read(t.binding.Scope[:])
	return t, nil
}

// The console owns the descriptor until its single worker exits. Polling
// bounds cancellation even while no user is typing. All diagnostics are
// generic and the private display never goes through the server log.
func (t *domainTerminal) wait(ctx context.Context, event int16) error {
	p := []unix.PollFd{{Fd: int32(t.fd), Events: event}}
	for ctx.Err() == nil && t.private() {
		n, e := unix.Poll(p, 100)
		if e == unix.EINTR {
			continue
		}
		if e != nil || p[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
			break
		}
		if n > 0 && p[0].Revents&event != 0 && t.private() && ctx.Err() == nil {
			return nil
		}
	}
	return errStrictDomainLocalHost
}
func (t *domainTerminal) display(ctx context.Context, msg string) error {
	data := []byte(msg)
	defer clear(data)
	for len(data) > 0 {
		if e := t.wait(ctx, unix.POLLOUT); e != nil {
			return e
		}
		n, e := unix.Write(t.fd, data)
		if e == unix.EINTR || e == unix.EAGAIN {
			continue
		}
		if e != nil || n <= 0 {
			return errStrictDomainLocalHost
		}
		data = data[n:]
	}
	return nil
}
func (t *domainTerminal) line(ctx context.Context) (string, error) {
	var buf [2048]byte
	defer clear(buf[:])
	for {
		if e := t.wait(ctx, unix.POLLIN); e != nil {
			return "", e
		}
		n, e := unix.Read(t.fd, buf[:])
		if e == unix.EINTR || e == unix.EAGAIN {
			continue
		}
		if e != nil || n < 1 || buf[n-1] != '\n' || !t.private() {
			return "", errStrictDomainLocalHost
		}
		return string(buf[:n-1]), nil
	}
}

type domainTerminalPrompt struct {
	terminal *domainTerminal
	expected string
}

func (t *domainTerminal) OpenDomainReview(ctx context.Context, body string) (strictproxy.DomainLocalReviewPrompt, error) {
	var nonce [6]byte
	rand.Read(nonce[:])
	reply := "confirm " + hex.EncodeToString(nonce[:])
	if t.display(ctx, "\n"+body+"\n输入 "+reply+" 确认本次操作，其他输入取消。\n> ") != nil {
		return nil, errStrictDomainLocalHost
	}
	return &domainTerminalPrompt{t, reply}, nil
}
func (p *domainTerminalPrompt) AwaitDomainAction(ctx context.Context) (strictproxy.DomainLocalReviewAction, error) {
	if p.terminal == nil || p.expected == "" {
		return 0, errStrictDomainLocalHost
	}
	expected := p.expected
	p.expected = ""
	line, e := p.terminal.line(ctx)
	if e != nil {
		return 0, e
	}
	if line == expected {
		return strictproxy.DomainLocalActionConfirm, nil
	}
	return strictproxy.DomainLocalActionCancel, nil
}
func (p *domainTerminalPrompt) Dismiss() { p.terminal = nil; p.expected = "" }

type strictDomainConsole struct {
	tty    *domainTerminal
	host   *strictDomainLocalHost
	source *strictproxy.DomainDNSExchangeSource
	once   sync.Once
	wg     sync.WaitGroup
}

func openStrictDomainConsole(ctx context.Context, hub *ports.Hub) (*strictDomainConsole, error) {
	device, source, e := strictproxy.NewLocalDomainObserver(ctx, hub)
	if e != nil {
		return nil, errStrictDomainLocalHost
	}
	tty, e := newDomainTerminal(ctx, device)
	if e != nil {
		source.Close()
		return nil, e
	}
	c := &strictDomainConsole{tty: tty, source: source}
	c.host, e = newStrictDomainLocalHost(tty.life, strictLocalSources{}, tty, tty, source)
	if e != nil || strictproxy.RegisterDomainLocalReviewController(hub, c.host.review) != nil || strictproxy.RegisterDomainLocalObservationAuthority(hub, c.host.observer) != nil {
		c.close()
		return nil, errStrictDomainLocalHost
	}
	return c, nil
}
func (c *strictDomainConsole) close() {
	c.once.Do(func() {
		c.source.Close()
		c.tty.cancel()
		c.host.Close()
		c.wg.Wait()
		unix.Close(c.tty.fd)
	})
}
func (c *strictDomainConsole) start(ctx context.Context) error {
	if !c.host.review.Bound(ctx) {
		return fmt.Errorf("%w (requires a supported backend and existing private strict-domain-owner directory)", errStrictDomainLocalHost)
	}
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer c.host.Close()
		defer c.tty.cancel()
		defer c.source.Close()
		c.run(ctx)
	}()
	return nil
}
func parseDomainEdit(line string) (dp.Config, error) {
	var cfg dp.Config
	if line == "disable" {
		return cfg, nil
	}
	fields := strings.Fields(line)
	if len(fields) < 2 || fields[0] != "edit" || len(fields) > dp.MaxRules+1 {
		return cfg, errStrictDomainLocalHost
	}
	cfg.Enabled = true
	for _, field := range fields[1:] {
		if len(field) < 2 {
			return dp.Config{}, errStrictDomainLocalHost
		}
		switch field[0] {
		case '=':
			cfg.Rules = append(cfg.Rules, dp.Rule{Name: field[1:], Scope: dp.Exact})
		case '*':
			cfg.Rules = append(cfg.Rules, dp.Rule{Name: field[1:], Scope: dp.Descendants})
		case '!':
			cfg.Exceptions = append(cfg.Exceptions, field[1:])
		default:
			return dp.Config{}, errStrictDomainLocalHost
		}
	}
	if plan, e := dp.BuildLocalPlan(cfg); e != nil || plan == nil {
		return dp.Config{}, errStrictDomainLocalHost
	}
	return cfg, nil
}
func (c *strictDomainConsole) run(ctx context.Context) {
	t := c.tty
	var revoke strictproxy.DomainLocalRevoke
	if t.display(ctx, "恢复已标记且阻断的设备请使用 recover 并重新填写完整规则，如 recover =one.invalid。\n") != nil {
		return
	}
	if t.display(ctx, "\n本机域名审核，设备 "+t.binding.Device+"。本次现场检查将向受保护 DNS 提交审核规则的匹配名和固定区域内的随机对照名。\n规则替换示例  edit =one.invalid *example.invalid !safe.example.invalid\n= 精确域名，* 仅子域，! 例外。disable 停用，rollback 回滚，revoke 撤回本次授权，exit 退出审核。\n退出或重启不会批准停用，缺少当前授权时可能持续阻断。\n") != nil {
		return
	}
	for t.display(ctx, "domain> ") == nil {
		line, e := t.line(ctx)
		if e != nil || line == "exit" {
			return
		}
		call, cancel := context.WithTimeout(ctx, 90*time.Second)
		message := "操作未完成，未确认新授权。\n"
		var next strictproxy.DomainLocalRevoke
		switch line {
		case "rollback":
			next, e = c.host.Rollback(call)
		case "revoke":
			if revoke != nil {
				prompt, err := t.OpenDomainReview(call, "撤回设备 "+t.binding.Device+" 最近一次授权。撤回可能保持阻断，不能替代停用审核。")
				if err == nil {
					action, err := prompt.AwaitDomainAction(call)
					prompt.Dismiss()
					if err == nil && action == strictproxy.DomainLocalActionConfirm && revoke(call) {
						revoke = nil
						message = "已撤回本次授权，等待实例停止核验。\n"
					}
				}
			}
		default:
			var cfg dp.Config
			if rules, ok := strings.CutPrefix(line, "recover "); ok {
				if cfg, e = parseDomainEdit("edit " + rules); e == nil && cfg.Enabled {
					next, e = c.host.review.Recover(call, cfg)
				}
				break
			}
			if cfg, e = parseDomainEdit(line); e == nil {
				next, e = c.host.Edit(call, cfg)
			}
		}
		cancel()
		if e == nil && next != nil {
			revoke = next
			message = "审核已确认，实际安装及效果仍需独立核验。\n"
		}
		if t.display(ctx, message) != nil {
			return
		}
	}
}
