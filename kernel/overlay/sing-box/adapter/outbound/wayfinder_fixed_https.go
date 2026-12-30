package outbound

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/log"
	M "github.com/sagernet/sing/common/metadata"
)

// This dedicated leaf has no general purpose dial path. The sole allowed
// route is TLS to the pinned proxy, CONNECT to a literal target, then TLS
// and one HEAD. The kernel never accepts a URL, dialer, tag or route from IPC.
type fixedHTTPSOptions struct {
	Proxy       string `json:"proxy"`
	ProxyName   string `json:"proxy_name"`
	Destination string `json:"destination"`
	ServerName  string `json:"server_name"`
	Path        string `json:"path"`
	Revision    uint64 `json:"revision"`
	Instance    string `json:"instance"`
}
type fixedHTTPSLeaf struct {
	Adapter
	options fixedHTTPSOptions
	seal    [32]byte
}

var fixedName = regexp.MustCompile("^[a-z0-9]([a-z0-9.-]{0,250}[a-z0-9])?$")
var fixedPath = regexp.MustCompile("^/[a-zA-Z0-9_./-]{0,126}$")

func fixedAddress(raw string) bool {
	a, e := netip.ParseAddrPort(raw)
	return e == nil && a.String() == raw && a.Port() != 0 && a.Addr().Is4() && a.Addr().IsGlobalUnicast() && !a.Addr().IsPrivate() && !a.Addr().IsLoopback() && !a.Addr().IsLinkLocalUnicast()
}

func RegisterWayfinderFixed(registry *Registry) {
	Register[fixedHTTPSOptions](registry, "wayfinder-fixed-https", func(_ context.Context, _ adapter.Router, _ log.ContextLogger, tag string, o fixedHTTPSOptions) (adapter.Outbound, error) {
		nonce, e := hex.DecodeString(o.Instance)
		if tag != "wf-fixed" || o.Revision == 0 || e != nil || len(nonce) != 32 ||
			!fixedAddress(o.Proxy) || !fixedAddress(o.Destination) || o.Proxy == o.Destination ||
			!fixedName.MatchString(o.ProxyName) || !fixedName.MatchString(o.ServerName) ||
			!fixedPath.MatchString(o.Path) || strings.Contains(o.Path, "..") || strings.Contains(o.Path, "//") {
			return nil, errFixedAdmission
		}
		seal := sha256.Sum256([]byte(fmt.Sprintf("wf-fixed-https-v1\x00%s\x00%s\x00%s\x00%s\x00%s\x00%d", o.Proxy, o.ProxyName, o.Destination, o.ServerName, o.Path, o.Revision)))
		return &fixedHTTPSLeaf{NewAdapter("wayfinder-fixed-https", tag, []string{"tcp"}, nil), o, seal}, nil
	})
}

func (l *fixedHTTPSLeaf) DialContext(context.Context, string, M.Socksaddr) (net.Conn, error) {
	return nil, errFixedAdmission
}
func (l *fixedHTTPSLeaf) ListenPacket(context.Context, M.Socksaddr) (net.PacketConn, error) {
	return nil, errFixedAdmission
}
func (l *fixedHTTPSLeaf) wayfinderFixedDiagnosticSeal() [32]byte { return l.seal }

type fixedPermitKey struct{}
type fixedPermit func(context.Context) bool

func fixedTLS(ctx context.Context, raw net.Conn, name string) (*tls.Conn, error) {
	c := tls.Client(raw, &tls.Config{ServerName: name, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}})
	if c.HandshakeContext(ctx) != nil || ctx.Err() != nil {
		return nil, errFixedAdmission
	}
	return c, nil
}
func fixedResponse(c net.Conn, method, request string) (int, error) {
	if _, e := io.WriteString(c, request); e != nil {
		return 0, errFixedAdmission
	}
	r := bufio.NewReader(io.LimitReader(c, 16385))
	response, e := http.ReadResponse(r, &http.Request{Method: method})
	if e != nil || response.StatusCode < 200 || response.StatusCode >= 300 || response.ProtoMajor != 1 || r.Buffered() != 0 {
		return 0, errFixedAdmission
	}
	return response.StatusCode, nil
}
func (l *fixedHTTPSLeaf) wayfinderFixedDiagnosticHEAD(ctx context.Context) (int, error) {
	permit, ok := ctx.Value(fixedPermitKey{}).(fixedPermit)
	deadline, bounded := ctx.Deadline()
	if !bounded || !ok || permit == nil || ctx.Err() != nil || !permit(ctx) || ctx.Err() != nil || !time.Now().Before(deadline) {
		return 0, errFixedAdmission
	}
	raw, e := (&net.Dialer{KeepAlive: -1}).DialContext(ctx, "tcp4", l.options.Proxy)
	if e != nil {
		return 0, errFixedAdmission
	}
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stop()
	if raw.SetDeadline(deadline) != nil {
		return 0, errFixedAdmission
	}
	proxy, e := fixedTLS(ctx, raw, l.options.ProxyName)
	if e != nil {
		return 0, e
	}
	dest := l.options.Destination
	if _, e = fixedResponse(proxy, "CONNECT", "CONNECT "+dest+" HTTP/1.1\r\nHost: "+dest+"\r\n\r\n"); e != nil || ctx.Err() != nil {
		return 0, errFixedAdmission
	}
	origin, e := fixedTLS(ctx, proxy, l.options.ServerName)
	if e != nil || ctx.Err() != nil {
		return 0, errFixedAdmission
	}
	host := l.options.ServerName
	if port := netip.MustParseAddrPort(dest).Port(); port != 443 {
		host = net.JoinHostPort(host, fmt.Sprint(port))
	}
	return fixedResponse(origin, "HEAD", "HEAD "+l.options.Path+" HTTP/1.1\r\nHost: "+host+"\r\nConnection: close\r\n\r\n")
}

// Attached only on the dedicated child. Other managers have no inherited port.
var startWayfinderFixed = func(*Manager) {}
