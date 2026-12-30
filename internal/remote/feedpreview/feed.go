// Package feedpreview contains an instrumentable, opt-in defensive HTTPS
// preview. It never writes the router's current subscription or settings.
package feedpreview

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

var ErrSource = errors.New("approved subscription source unavailable")
var ErrIdentity = errors.New("candidate node identity changed")
var ErrEmpty = errors.New("subscription did not contain supported data")

const bodyLimit = 512 << 10

var domain = regexp.MustCompile("^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\\.)+[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$")
var nodeID = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")
var keyDigest = regexp.MustCompile("^[a-f0-9]{64}$")

type Resolve func(context.Context, string) ([]netip.Addr, error)

var forbidden = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}
var globalIPv6 = netip.MustParsePrefix("2000::/3")

func permittedHostAddress(a netip.Addr) bool {
	if !a.IsValid() || a.Zone() != "" {
		return false
	}
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || (a.Is6() && !globalIPv6.Contains(a)) {
		return false
	}
	return !slices.ContainsFunc(forbidden, func(p netip.Prefix) bool { return p.Contains(a) })
}

type policy struct{ allowed map[string]struct{} }

func newPolicy(names []string) (policy, error) {
	if len(names) == 0 || len(names) > 16 {
		return policy{}, ErrSource
	}
	p := policy{map[string]struct{}{}}
	for _, h := range names {
		if len(h) > 253 || !domain.MatchString(h) {
			return policy{}, ErrSource
		}
		p.allowed[h] = struct{}{}
	}
	return p, nil
}

func (p policy) check(raw string) (*url.URL, error) {
	if len(raw) > 4096 || strings.ContainsAny(raw, "\r\n\t") {
		return nil, ErrSource
	}
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" || u.ForceQuery ||
		(u.Port() != "" && u.Port() != "443") {
		return nil, ErrSource
	}
	h := u.Hostname()
	if u.Host != h && u.Host != h+":443" {
		return nil, ErrSource
	}
	if _, ok := p.allowed[h]; !ok {
		return nil, ErrSource
	}
	return u, nil
}

func (p policy) selectIPs(ctx context.Context, host string, lookup Resolve) ([]netip.Addr, error) {
	if _, ok := p.allowed[host]; !ok || lookup == nil {
		return nil, ErrSource
	}
	addresses, e := lookup(ctx, host)
	if e != nil || len(addresses) == 0 || len(addresses) > 8 {
		return nil, ErrSource
	}
	for _, a := range addresses {
		if !permittedHostAddress(a) {
			return nil, ErrSource
		}
	}
	return slices.Clone(addresses), nil
}

type Candidate struct{ content []byte }

// WithBytes limits the raw source to the caller's in-memory parser; callers
// must never log or return the feed text. The candidate does not format it.
func (c Candidate) WithBytes(parse func([]byte) error) error {
	defer clear(c.content)
	if len(c.content) == 0 || parse == nil {
		return ErrEmpty
	}
	return parse(c.content)
}
func (Candidate) String() string     { return "[private candidate feed]" }
func (c Candidate) GoString() string { return c.String() }

// FetchLab uses only an explicitly approved, same-origin HTTPS source. It
// resolves and checks addresses itself and dials the checked numeric IP,
// while normal TLS validates the original hostname. No system HTTP proxy,
// credentials, fallback URL or cache write is used. The shipped Wayfinder
// entry points do not invoke it.
func FetchLab(ctx context.Context, enabled bool, raw string, approvals []string, lookup Resolve) (Candidate, error) {
	if !enabled {
		return Candidate{}, ErrSource
	}
	p, e := newPolicy(approvals)
	if e != nil {
		return Candidate{}, e
	}
	u, e := p.check(raw)
	if e != nil {
		return Candidate{}, e
	}
	if lookup == nil {
		lookup = func(c context.Context, h string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(c, "ip", h)
		}
	}
	c, done := context.WithTimeout(ctx, 12*time.Second)
	defer done()
	dialer := net.Dialer{Timeout: 4 * time.Second}
	t := &http.Transport{
		Proxy: nil, DisableKeepAlives: true, DisableCompression: true, TLSHandshakeTimeout: 4 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second, MaxResponseHeaderBytes: 16 << 10,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		DialContext: func(c context.Context, network, address string) (net.Conn, error) {
			host, port, e := net.SplitHostPort(address)
			if e != nil || port != "443" || host != u.Hostname() || network != "tcp" {
				return nil, ErrSource
			}
			ips, e := p.selectIPs(c, host, lookup)
			if e != nil {
				return nil, ErrSource
			}
			for _, ip := range ips {
				conn, e := dialer.DialContext(c, "tcp", net.JoinHostPort(ip.Unmap().String(), port))
				if e == nil {
					return conn, nil
				}
			}
			return nil, ErrSource
		},
	}
	defer t.CloseIdleConnections()
	client := &http.Client{Transport: t, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return ErrSource
		}
		next, e := p.check(req.URL.String())
		if e != nil || next.Hostname() != u.Hostname() {
			return ErrSource
		}
		req.Header.Del("Referer")
		return nil
	}}
	return fetch(c, client, u)
}

type getter interface {
	Do(*http.Request) (*http.Response, error)
}

func fetch(ctx context.Context, client getter, source *url.URL) (Candidate, error) {
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, source.String(), nil)
	if e != nil {
		return Candidate{}, ErrSource
	}
	resp, e := client.Do(req)
	if e != nil || resp == nil {
		return Candidate{}, ErrSource
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > bodyLimit || resp.Header.Get("Content-Encoding") != "" {
		return Candidate{}, ErrSource
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, bodyLimit+1))
	if e != nil || len(b) > bodyLimit {
		clear(b)
		return Candidate{}, ErrSource
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		clear(b)
		return Candidate{}, ErrEmpty
	}
	return Candidate{b}, nil
}

type Node struct {
	ID, Label, EndpointID, IdentityDigest string
}
type Feed struct {
	Rows        []Node
	LastSuccess time.Time
}

// Compare keeps a private copied old snapshot on any invalid candidate.
// Identical labels do not authorize replacements: a changed stable endpoint
// or key is rejected. A used stable ID cannot disappear without deliberate
// operator review. This does not commit anything.
func Compare(current Feed, proposed []Node, observed time.Time) (Feed, error) {
	copyOld := func() Feed { return Feed{slices.Clone(current.Rows), current.LastSuccess} }
	if len(proposed) == 0 || len(proposed) > 4096 || observed.IsZero() || observed.Before(current.LastSuccess) {
		return copyOld(), ErrEmpty
	}
	prior := make(map[string]Node, len(current.Rows))
	for _, p := range current.Rows {
		prior[p.ID] = p
	}
	seen := make(map[string]bool, len(proposed))
	for _, p := range proposed {
		if !nodeID.MatchString(p.ID) || !nodeID.MatchString(p.EndpointID) || !keyDigest.MatchString(p.IdentityDigest) ||
			len(p.Label) == 0 || len(p.Label) > 128 || seen[p.ID] {
			return copyOld(), ErrIdentity
		}
		if old, ok := prior[p.ID]; ok && (old.EndpointID != p.EndpointID || old.IdentityDigest != p.IdentityDigest) {
			return copyOld(), ErrIdentity
		}
		seen[p.ID] = true
	}
	for _, p := range current.Rows {
		if !seen[p.ID] {
			return copyOld(), ErrIdentity
		}
	}
	return Feed{slices.Clone(proposed), observed}, nil
}
