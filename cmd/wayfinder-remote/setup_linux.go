package main

import (
	"context"
	"io"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"regexp"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/time/rate"
	"wayfinder/internal/remote/productipc"
)

// This unprivileged process relays only opaque TLS bytes to the local
// registration socket. It receives no certificate key, credentials or API.
func runLocalSetup(device string) error {
	if !regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,15}$`).MatchString(device) || device == "lo" {
		return errProduct
	}
	if unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) != nil {
		return errProduct
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var group sync.WaitGroup
	defer group.Wait()
	// Reload the LAN address when DHCP or netifd changes it. Never fall
	// back to a wildcard, WAN, or user-supplied browser address.
	var previous netip.Prefix
	var index int
	var finished <-chan struct{}
	var release context.CancelFunc
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		now := setupNetwork(device)
		current := 0
		if d, err := net.InterfaceByName(device); err == nil {
			current = d.Index
		}
		select {
		case <-finished:
			previous = netip.Prefix{}
			finished = nil
		default:
		}
		if now != previous || current != index {
			index = current
			if release != nil {
				release()
				release = nil
			}
			previous = netip.Prefix{}
			if now.IsValid() {
				live, stop := context.WithCancel(ctx)
				ln, e := setupListen(live, device, now)
				if e != nil {
					stop()
				} else {
					previous = now
					release = stop
					done := make(chan struct{})
					finished = done
					group.Go(func() { defer close(done); serveSetup(live, ln, now) })
				}
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func setupNetwork(device string) netip.Prefix {
	d, e := net.InterfaceByName(device)
	if e != nil || d.Flags&net.FlagUp == 0 || d.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
		return netip.Prefix{}
	}
	addrs, e := d.Addrs()
	if e != nil {
		return netip.Prefix{}
	}
	var out netip.Prefix
	for _, v := range addrs {
		p, e := netip.ParsePrefix(v.String())
		if e != nil || !p.Addr().Is4() || !p.Addr().IsPrivate() || p.Bits() < 8 || p.Bits() > 30 {
			continue
		}
		if out.IsValid() {
			return netip.Prefix{}
		}
		out = p
	}
	return out
}

func setupListen(ctx context.Context, device string, p netip.Prefix) (net.Listener, error) {
	cfg := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var e error
		if err := raw.Control(func(fd uintptr) { e = unix.BindToDevice(int(fd), device) }); err != nil {
			return err
		}
		return e
	}}
	return cfg.Listen(ctx, "tcp4", net.JoinHostPort(p.Addr().String(), "24877"))
}

func setupClient(local netip.Prefix, addr net.Addr) bool {
	v, ok := addr.(*net.TCPAddr)
	if !ok {
		return false
	}
	remote := v.AddrPort().Addr().Unmap()
	return local.IsValid() && remote.Is4() && remote.IsPrivate() && local.Contains(remote) &&
		remote != local.Addr() && remote != local.Masked().Addr()
}

func serveSetup(ctx context.Context, ln net.Listener, p netip.Prefix) {
	defer ln.Close()
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()
	slots := make(chan struct{}, 6)
	budget := rate.NewLimiter(rate.Every(time.Second), 6)
	var wg sync.WaitGroup
	defer wg.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for {
		client, e := ln.Accept()
		if e != nil {
			return
		}
		if !setupClient(p, client.RemoteAddr()) || !budget.Allow() {
			_ = client.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
			wg.Go(func() { defer func() { <-slots }(); relaySetup(ctx, client) })
		default:
			_ = client.Close()
		}
	}
}

func relaySetup(ctx context.Context, client net.Conn) {
	defer client.Close()
	d := net.Dialer{Timeout: 2 * time.Second}
	owner, e := d.DialContext(ctx, "unix", productipc.Setup)
	if e != nil {
		return
	}
	defer owner.Close()
	if !productipc.Peer(owner, 0) {
		return
	}
	until := time.Now().Add(31 * time.Minute)
	if owner.SetDeadline(until) != nil || client.SetDeadline(until) != nil {
		return
	}
	stop := context.AfterFunc(ctx, func() { _ = owner.Close(); _ = client.Close() })
	defer stop()
	// Only bounded enrollment frames, no HTTP or arbitrary port forwarding.
	done := make(chan struct{})
	go func() {
		_, _ = io.CopyN(owner, client, 2<<20)
		_ = client.Close()
		_ = owner.Close()
		close(done)
	}()
	_, _ = io.CopyN(client, owner, 16<<20)
	_ = owner.Close()
	_ = client.Close()
	<-done
}
