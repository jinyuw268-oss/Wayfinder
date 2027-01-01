package runtime

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"wayfinder/internal/remote"
)

// A connected edge is insufficient. Its fixed local target must also belong
// to the installed ingress account and reject a request without Access proof.
func (p *phoneOwner) localIngressReady(ctx context.Context) bool {
	f, err := os.Open("/proc/net/tcp")
	if err != nil {
		return false
	}
	defer f.Close()
	if !phoneListeners(f, p.accounts.Ingress, p.accounts.Connector) {
		return false
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:24876"+remote.Path, nil)
	if e != nil {
		return false
	}
	transport := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 8192,
		DialContext: (&net.Dialer{Timeout: time.Second}).DialContext}
	client := http.Client{Timeout: 2 * time.Second, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	resp, e := client.Do(req)
	if e != nil {
		return false
	}
	defer resp.Body.Close()
	body, e := io.ReadAll(io.LimitReader(resp.Body, 64))
	return e == nil && resp.StatusCode == http.StatusNotFound && resp.Header.Get("Cache-Control") == "no-store" && string(body) == "404 page not found\n"
}

func phoneListeners(proc io.Reader, ingress, connector uint32) bool {
	if ingress == 0 || connector == 0 || ingress == connector {
		return false
	}
	expected := map[string]uint32{"612C": ingress, "612E": connector}
	found := map[string]bool{}
	s := bufio.NewScanner(proc)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) < 8 || fields[3] != "0A" {
			continue
		}
		host, port, ok := strings.Cut(fields[1], ":")
		uid, known := expected[port]
		if !known || !ok {
			continue
		}
		if found[port] || host != "0100007F" || fields[7] != strconv.FormatUint(uint64(uid), 10) {
			return false
		}
		found[port] = true
	}
	return s.Err() == nil && len(found) == len(expected)
}
