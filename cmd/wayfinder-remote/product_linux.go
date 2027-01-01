package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"wayfinder/internal/remote"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/directnet"
	"wayfinder/internal/remote/productipc"
	"wayfinder/internal/remote/trustprep"
)

var errProduct = errors.New("remote product configuration or local authority unavailable")

func productCommand(args []string) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}
	switch args[0] {
	case "product-check-accounts":
		if len(args) != 1 {
			return true, errProduct
		}
		return true, directnet.CheckAccounts()
	case "product-key-dial":
		if len(args) != 1 {
			return true, errProduct
		}
		return true, directnet.DialKeySocket()
	case "product-tunnel":
		if len(args) > 2 || os.Geteuid() != 0 {
			return true, errProduct
		}
		if len(args) == 1 {
			return true, directnet.StartConnector("")
		}
		return true, directnet.StartConnector(args[1])
	case "product-pin":
		if os.Geteuid() != 0 || len(args) != 1 {
			return true, errProduct
		}
		_, pin, err := remote.LoadIdentity(filepath.Join(ownerState, "router-identity"))
		if err != nil {
			return true, errProduct
		}
		fmt.Fprintln(os.Stdout, pin)
		return true, nil
	case "product-init":
		if len(args) != 1 {
			return true, errProduct
		}
		return true, initializeProduct()
	case "product-setup":
		if len(args) != 2 || os.Geteuid() == 0 || os.Getegid() == 0 {
			return true, errProduct
		}
		return true, runLocalSetup(args[1])
	case "product-ingress":
		f := flag.NewFlagSet(args[0], flag.ContinueOnError)
		port := f.Int("port", 24876, "loopback session port")
		if f.Parse(args[1:]) != nil || f.NArg() != 0 || *port < 1024 || *port > 65535 || os.Geteuid() == 0 || os.Getegid() == 0 {
			return true, errProduct
		}
		return true, runIngress(*port)
	}
	return false, nil
}

const ownerHome = "/etc/wayfinder-remote-product"
const ownerState = ownerHome + "/state"

func initializeProduct() error {
	if os.Geteuid() != 0 {
		return errProduct
	}
	for _, p := range []string{"/", "/etc", ownerHome} {
		var st unix.Stat_t
		if unix.Lstat(p, &st) != nil || st.Uid != 0 || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&0022 != 0 ||
			p == ownerHome && st.Mode&0777 != 0700 {
			return errProduct
		}
	}
	// Publish only a completely initialized state. Never reuse or replace
	// existing secrets, even if the existing state appears incomplete.
	if _, e := os.Lstat(ownerState); !os.IsNotExist(e) {
		return errProduct
	}
	tmp, e := os.MkdirTemp(ownerHome, ".initialize-")
	if e != nil {
		return errProduct
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(tmp)
		}
	}()
	if trustprep.Init(filepath.Join(tmp, "trust")) != nil || changeplan.CreateLabJournal(filepath.Join(tmp, "strict-journal")) != nil ||
		changeplan.CreateLabJournal(filepath.Join(tmp, "operations")) != nil {
		return errProduct
	}
	private := filepath.Join(tmp, "router-identity")
	if changeplan.CreateSealedCredentialFixture(filepath.Join(tmp, "vault")) != nil {
		return errProduct
	}
	var wrapping [32]byte
	rand.Read(wrapping[:])
	defer clear(wrapping[:])
	key, e := os.OpenFile(filepath.Join(tmp, "vault.key"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return errProduct
	}
	n, writeErr := key.Write(wrapping[:])
	syncErr := key.Sync()
	closeErr := key.Close()
	if n != 32 || writeErr != nil || syncErr != nil || closeErr != nil {
		return errProduct
	}
	pin, e := remote.InitProductIdentity(private)
	if e != nil {
		return errProduct
	}
	if _, p, e := remote.LoadIdentity(private); e != nil || p != pin {
		return errProduct
	}
	for _, dir := range []string{private, tmp} {
		if e := syncOwnerDir(dir); e != nil {
			return errProduct
		}
	}
	if unix.Renameat2(unix.AT_FDCWD, tmp, unix.AT_FDCWD, ownerState, unix.RENAME_NOREPLACE) != nil {
		return errProduct
	}
	published = true
	if syncOwnerDir(ownerHome) != nil {
		return errProduct
	}
	fmt.Fprintln(os.Stdout, pin)
	return nil
}

func syncOwnerDir(dir string) error {
	f, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}

func ownerDial(ctx context.Context, _, _ string) (net.Conn, error) {
	d := net.Dialer{Timeout: 2 * time.Second}
	conn, e := d.DialContext(ctx, "unix", productipc.Session)
	if e != nil {
		return nil, errProduct
	}
	if !productipc.Peer(conn, 0) {
		_ = conn.Close()
		return nil, errProduct
	}
	return conn, nil
}

func productIngress() http.Handler {
	transport := &http.Transport{DialContext: ownerDial, MaxConnsPerHost: 16, DisableCompression: true, ResponseHeaderTimeout: 8 * time.Second, IdleConnTimeout: 4 * time.Second}
	// No caller-supplied upstream, request body, administrative cookie,
	// Origin, forward headers, or arbitrary HTTP method crosses this socket.
	proxy := &httputil.ReverseProxy{
		Transport: transport,
		ErrorLog:  log.New(io.Discard, "", 0),
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme = "http"
			p.Out.URL.Host = "localhost"
			p.Out.Host = "localhost"
			p.Out.Header = make(http.Header)
			for _, name := range []string{"Cf-Access-Jwt-Assertion", "Sec-Websocket-Version", "Sec-Websocket-Key", "Sec-Websocket-Protocol"} {
				p.Out.Header.Set(name, p.In.Header.Get(name))
			}
			p.Out.Header.Set("Connection", "Upgrade")
			p.Out.Header.Set("Upgrade", "websocket")
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(http.StatusServiceUnavailable) },
	}
	slots := make(chan struct{}, 16)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || host != "127.0.0.1" || r.RequestURI != remote.Path || r.Method != "GET" || !r.ProtoAtLeast(1, 1) ||
			r.ContentLength != 0 || len(r.TransferEncoding) != 0 || len(r.Header.Values("Origin")) != 0 ||
			!strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || !headerUpgrade(r.Header.Get("Connection")) ||
			r.Header.Get("Sec-Websocket-Version") != "13" || !strings.HasPrefix(r.Header.Get("Sec-Websocket-Protocol"), "wayfinder-product-") {
			http.NotFound(w, r)
			return
		}
		for _, name := range []string{"Cf-Access-Jwt-Assertion", "Sec-Websocket-Version", "Sec-Websocket-Key", "Sec-Websocket-Protocol", "Upgrade", "Connection"} {
			if len(r.Header.Values(name)) != 1 || r.Header.Get(name) == "" || name != "Connection" && strings.Contains(r.Header.Get(name), ",") {
				http.NotFound(w, r)
				return
			}
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.WriteHeader(503)
			return
		}
		proxy.ServeHTTP(w, r)
	})
}

func headerUpgrade(v string) bool {
	for _, s := range strings.Split(v, ",") {
		if strings.EqualFold(strings.TrimSpace(s), "upgrade") {
			return true
		}
	}
	return false
}

func runIngress(port int) error {
	ln, e := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if e != nil {
		return errProduct
	}
	defer ln.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := http.Server{Handler: productIngress(), BaseContext: func(net.Listener) context.Context { return ctx },
		MaxHeaderBytes: 24 << 10, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 5 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	go func() { <-ctx.Done(); _ = srv.Close() }()
	e = srv.Serve(ln)
	if errors.Is(e, http.ErrServerClosed) {
		return nil
	}
	return e
}
