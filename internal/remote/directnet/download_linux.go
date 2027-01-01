package directnet

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"golang.org/x/sys/unix"
)

// The automatic path never installs over the distribution's cloudflared,
// reads a default login or changes /etc/resolv.conf. Published checksums:
// https://github.com/cloudflare/cloudflared/releases/tag/2026.12.2
const (
	ConnectorPath = "/usr/libexec/wayfinder-phone/cloudflared"
	releaseURL    = "https://github.com/cloudflare/cloudflared/releases/download/2026.12.2/cloudflared-linux-"
	maxConnector  = 80 << 20
)

func connectorHash() string {
	switch runtime.GOARCH {
	case "amd64":
		return "758796d8fdea3c095a6899865e50a7a80b99d12d63a6e0e881ac14dcb1da51c2"
	case "arm64":
		return "4dcab96c353485a9b7f3919c2762f2875560553469460c821a696b6f16e2d947"
	default:
		return ""
	}
}

func verifiedConnector(f *os.File) bool {
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxConnector+1))
	return n > 0 && n <= maxConnector && err == nil && hex.EncodeToString(h.Sum(nil)) == connectorHash()
}

func connectorRedirect(r *http.Request, via []*http.Request) error {
	u := r.URL
	if len(via) != 1 || u.Scheme != "https" || u.Host != "release-assets.githubusercontent.com" || u.User != nil || u.Fragment != "" {
		return unavailable
	}
	return nil
}

func fetchConnector(ctx context.Context, dst *os.File) error {
	if connectorHash() == "" {
		return unavailable
	}
	client := http.Client{Timeout: 150 * time.Second, CheckRedirect: connectorRedirect, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, DisableCompression: true, DisableKeepAlives: true,
		MaxResponseHeaderBytes: 32 << 10, TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 25 * time.Second,
	}}
	defer client.CloseIdleConnections()
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, releaseURL+runtime.GOARCH, nil)
	if e != nil {
		return unavailable
	}
	resp, e := client.Do(req)
	if e != nil {
		return unavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.ContentLength > maxConnector || resp.ContentLength == 0 {
		return unavailable
	}
	n, e := io.Copy(dst, io.LimitReader(resp.Body, maxConnector+1))
	if e != nil || n > maxConnector || n == 0 || resp.ContentLength > 0 && resp.ContentLength != n {
		return unavailable
	}
	if _, e = dst.Seek(0, io.SeekStart); e != nil || !verifiedConnector(dst) {
		return unavailable
	}
	return nil
}

// InstallConnector publishes only the verified executable. A caller may
// remove only the file it just created and only while its identity matches.
func InstallConnector(ctx context.Context) (func() error, error) {
	noop := func() error { return nil }
	if os.Geteuid() != 0 || ctx.Err() != nil {
		return nil, unavailable
	}
	if f, e := secureFile(ConnectorPath, 0755); e == nil {
		defer f.Close()
		if verifiedConnector(f) {
			return noop, nil
		}
		return nil, unavailable
	}
	if _, e := os.Lstat(ConnectorPath); !os.IsNotExist(e) {
		return nil, unavailable
	}
	dir := filepath.Dir(ConnectorPath)
	var st unix.Stat_t
	if unix.Lstat(dir, &st) != nil || st.Uid != 0 || st.Mode != unix.S_IFDIR|0755 {
		return nil, unavailable
	}
	f, e := os.CreateTemp(dir, ".download-")
	if e != nil {
		return nil, unavailable
	}
	closed, published := false, false
	defer func() {
		if !closed {
			_ = f.Close()
		}
		if !published {
			_ = os.Remove(f.Name())
		}
	}()
	if fetchConnector(ctx, f) != nil || f.Chmod(0755) != nil || f.Sync() != nil {
		return nil, unavailable
	}
	expected, e := f.Stat()
	closed = true
	if f.Close() != nil || e != nil || ctx.Err() != nil {
		return nil, unavailable
	}
	if unix.Renameat2(unix.AT_FDCWD, f.Name(), unix.AT_FDCWD, ConnectorPath, unix.RENAME_NOREPLACE) != nil {
		return nil, unavailable
	}
	published = true
	remove := func() error {
		found, err := os.Lstat(ConnectorPath)
		if err != nil || !os.SameFile(expected, found) {
			return unavailable
		}
		return os.Remove(ConnectorPath)
	}
	parent, e := os.Open(dir)
	if e != nil {
		_ = remove()
		return nil, unavailable
	}
	defer parent.Close()
	if parent.Sync() != nil {
		_ = remove()
		return nil, unavailable
	}
	return remove, nil
}
