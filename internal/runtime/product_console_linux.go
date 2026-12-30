package runtime

import (
	"context"
	"crypto/tls"
	json "encoding/json/v2"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
	"wayfinder/internal/apiregistry"
	"wayfinder/internal/ports"
	"wayfinder/internal/remote"
	"wayfinder/internal/remote/trustprep"
)

type productConsoleConfig struct {
	Port int    `json:"port"`
	Cert string `json:"cert"`
	Key  string `json:"key"`
}

type ownerBinding struct {
	Router string `json:"router"`
	Pin    string `json:"pin"`
	Issuer string `json:"issuer"`
	Origin string `json:"origin,omitempty"`
}

func (o productOwnerAdmin) binding() ownerBinding {
	return ownerBinding{Router: o.router, Pin: o.pin, Issuer: o.issuer, Origin: o.origin}
}

type ownerDiagnostics struct {
	ownerBinding
	Audience    string   `json:"audience"`
	CheckedAt   string   `json:"checkedAt"`
	ClockSane   bool     `json:"clockSane"`
	FreeMiB     *uint64  `json:"freeMiB,omitempty"`
	Frozen      bool     `json:"frozen"`
	Armed       bool     `json:"armed"`
	Ingress     string   `json:"localIngress"`
	Panel       string   `json:"panel"`
	PanelAt     string   `json:"panelAt,omitempty"`
	Kernel      string   `json:"kernel"`
	KernelAt    string   `json:"kernelAt,omitempty"`
	Connector   string   `json:"connector"`
	ConnectorAt string   `json:"connectorAt,omitempty"`
	Access      string   `json:"lastAccess,omitempty"`
	Handshake   string   `json:"lastHandshake,omitempty"`
	ScopedRead  string   `json:"lastScopedRead,omitempty"`
	Replacement bool     `json:"deviceReplacement"`
	Recovery    bool     `json:"independentRecovery"`
	Objects     []string `json:"objects"`
	Unavailable []string `json:"unavailable,omitempty"`
}

func ownerStamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func (o productOwnerAdmin) allowedRefs() []string {
	ids := []string{"catalog"}
	for _, ref := range o.refs {
		ids = append(ids, ref.RemoteID)
	}
	return ids
}

func rotateProductIdentity(dir, pin string) (any, error) {
	// The store has already rotated its trust generation, invalidated
	// invitations and disarmed. Never re-arm through this old server.
	if _, original, e := remote.LoadIdentity(dir); e != nil || original != pin {
		return nil, trustprep.ErrDenied
	}
	parent := filepath.Dir(dir)
	stage, err := os.MkdirTemp(parent, ".rotate-")
	if err != nil {
		return nil, trustprep.ErrUnsafe
	}
	defer func() {
		for _, name := range []string{"router-p0-cert.pem", "router-p0-key.pem", "p0-devices.json"} {
			_ = os.Remove(filepath.Join(stage, name))
		}
		_ = os.Remove(stage)
	}()
	next, err := remote.InitProductIdentity(stage)
	if err != nil || next == pin {
		return nil, trustprep.ErrUnsafe
	}
	if _, checked, e := remote.LoadIdentity(stage); e != nil || checked != next {
		return nil, trustprep.ErrUnsafe
	}
	if unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, dir, unix.RENAME_EXCHANGE) != nil {
		return nil, trustprep.ErrUnsafe
	}
	fd, e := os.Open(parent)
	if e != nil {
		return nil, trustprep.ErrUnsafe
	}
	defer fd.Close()
	if fd.Sync() != nil {
		return nil, trustprep.ErrUnsafe
	}
	return struct {
		Pin string `json:"pin"`
	}{next}, nil
}

// The local browser uses a dedicated TLS-only loopback listener. Only the
// existing login/logout handlers are reachable here. It never handles
// password setup, proxy administration or the remote WebSocket protocol.
func newProductConsole(ctx context.Context, c productConsoleConfig, admin productOwnerAdmin, hub *ports.Hub) (func() error, error) {
	if c.Port < 1024 || c.Port > 65535 {
		return nil, trustprep.ErrInvalid
	}
	cert, e := readRemoteOwnerFile(c.Cert)
	if e != nil {
		return nil, e
	}
	key, e := readRemoteOwnerFile(c.Key)
	if e != nil {
		return nil, e
	}
	defer clear(key)
	pair, e := tls.X509KeyPair(cert, key)
	if e != nil || pair.Leaf == nil || pair.Leaf.VerifyHostname("127.0.0.1") != nil ||
		time.Now().Before(pair.Leaf.NotBefore) || !time.Now().Before(pair.Leaf.NotAfter) {
		return nil, trustprep.ErrInvalid
	}
	host := "127.0.0.1:" + strconv.Itoa(c.Port)
	assets := make(map[string][]byte)
	types := map[string]string{"/owner.html": "text/html; charset=utf-8", "/owner.js": "text/javascript; charset=utf-8", "/owner.css": "text/css; charset=utf-8"}
	for name := range types {
		path := "/usr/libexec/wayfinder-remote-owner" + name
		var st unix.Stat_t
		if unix.Lstat(path, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != 0 || st.Mode&0022 != 0 || st.Size < 1 || st.Size > 512<<10 {
			return nil, trustprep.ErrUnsafe
		}
		data, e := os.ReadFile(path)
		if e != nil {
			return nil, trustprep.ErrUnsafe
		}
		assets[name] = data
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'")
		path := r.URL.RequestURI()
		if r.TLS == nil || r.Host != host || ctx.Err() != nil {
			http.NotFound(w, r)
			return
		}
		if r.Method == "GET" {
			if path == "/" {
				path = "/owner.html"
			}
			if body, ok := assets[path]; ok {
				w.Header().Set("Content-Type", types[path])
				_, _ = w.Write(body)
				return
			}
		}
		if r.Method != "POST" || len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != "https://"+host ||
			r.Header.Get(apiregistry.ClientHeader) != apiregistry.ClientHeaderValue || r.Header.Get("Content-Type") != "application/json" {
			http.NotFound(w, r)
			return
		}
		r = r.WithContext(ports.WithHub(r.Context(), hub))
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		switch path {
		case "/api/wayfinder/v1/auth/login", "/api/wayfinder/v1/auth/logout":
			id := apiregistry.EpAuthLogin
			if path == "/api/wayfinder/v1/auth/logout" {
				id = apiregistry.EpAuthLogout
			}
			h, ok := apiregistry.HandlerFor(id)
			if !ok || h(w, r) != nil {
				http.Error(w, "authentication denied", http.StatusForbidden)
			}
		case "/api/wayfinder/v1/remote-owner":
			auth, ok := apiregistry.CurrentAuthenticator().(ownerCredentials)
			if !ok || len(r.Header.Values("Cookie")) != 1 {
				http.Error(w, "login required", 403)
				return
			}
			body, e := io.ReadAll(r.Body)
			defer clear(body)
			var req ownerAction
			if e != nil || json.Unmarshal(body, &req, json.RejectUnknownMembers(true)) != nil || len(req.Password) == 0 || len(req.Password) > 1024 {
				http.Error(w, "invalid owner request", 400)
				return
			}
			answer, e := admin.perform(r, &req, auth)
			if e != nil {
				http.Error(w, "approval denied", 403)
				return
			}
			raw, e := json.Marshal(answer)
			if e != nil {
				http.Error(w, "owner unavailable", 503)
				return
			}
			defer clear(raw)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(raw)
		default:
			http.NotFound(w, r)
		}
	})
	server := &http.Server{Handler: handler, BaseContext: func(net.Listener) context.Context { return ctx },
		TLSConfig:      &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}},
		MaxHeaderBytes: 16 << 10, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second,
		IdleTimeout: 15 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	ln, e := net.Listen("tcp4", host)
	if e != nil {
		return nil, e
	}
	go func() {
		if e := server.ServeTLS(ln, "", ""); e != nil && !errors.Is(e, http.ErrServerClosed) {
			_ = admin.trust.FreezeOnAdministrativeChange()
		}
	}()
	return server.Close, nil
}
