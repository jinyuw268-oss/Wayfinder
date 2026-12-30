package remote

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	json "encoding/json/v2"
)

// ConnectorReady samples only an owner-configured loopback listener.
type ConnectorReady struct {
	client *http.Client
	url    string
	busy   chan struct{}
}

// NewConnectorReady is disabled on port zero. The operator may point to the local connector's readiness listener only.
// No request parameter, proxy, DNS lookup, redirect, header or credential
// can change this fixed literal IPv4 endpoint.
func NewConnectorReady(port int) (*ConnectorReady, error) {
	if port == 0 {
		return nil, nil
	}
	if port < 1024 || port > 65535 {
		return nil, errors.New("dedicated local connector metrics port invalid")
	}
	dial := net.Dialer{Timeout: 600 * time.Millisecond}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	transport := &http.Transport{DisableKeepAlives: true, DisableCompression: true,
		MaxResponseHeaderBytes: 4096,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if network != "tcp" || address != addr {
				return nil, errors.New("connector probe is local only")
			}
			return dial.DialContext(ctx, "tcp4", addr)
		}}
	return &ConnectorReady{&http.Client{Timeout: 750 * time.Millisecond, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		"http://" + addr + "/ready", make(chan struct{}, 1)}, nil
}

// Sample reports the connector's local readiness, never a phone or Access result.
func (p *ConnectorReady) Sample(ctx context.Context) (string, time.Time) {
	if p == nil || ctx.Err() != nil {
		return "unknown", time.Time{}
	}
	select {
	case p.busy <- struct{}{}:
		defer func() { <-p.busy }()
	default:
		return "unknown", time.Time{}
	}
	q, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url, nil)
	if err != nil {
		return "unknown", time.Time{}
	}
	r, err := p.client.Do(q)
	if ctx.Err() != nil {
		if r != nil {
			_ = r.Body.Close()
		}
		return "unknown", time.Time{}
	}
	if err != nil {
		return "unavailable", time.Now()
	}
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1025))
	defer clear(raw)
	var out struct {
		Status int   `json:"status"`
		Count  *uint `json:"readyConnections"`
	}
	// Leave out ConnectorID entirely: it is irrelevant to the report.
	if err != nil || len(raw) > 1024 || json.Unmarshal(raw, &out) != nil ||
		r.StatusCode != out.Status || out.Count == nil {
		return "unknown", time.Time{}
	}
	switch {
	case out.Status == 200 && *out.Count > 0:
		return "observed", time.Now()
	case out.Status == 503 && *out.Count == 0:
		return "unavailable", time.Now()
	default:
		return "unknown", time.Time{}
	}
}
