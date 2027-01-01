// Package cfsetup provisions one new Wayfinder Access application, named
// Tunnel and DNS record for a locally authenticated administrator. It never
// updates an existing application, zone, organization, plan or identity provider.
package cfsetup

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Config is provided by the local owner, never decoded from a phone request.
// The helper must have its own non-root account and empty supplementary groups.
// Install must abort on cancellation, never overwrite an existing configuration,
// and undo its own partial changes before returning an error. A nil result
// commits the installation, even if cancellation races the return.
type Config struct {
	UID, GID      uint32
	Install       func(context.Context, Connection) error
	workspaceLock *os.File
}

// Connection is only for the local owner. Token is valid only during Install.
type Connection struct {
	Origin, Issuer, Audience string
	Token                    []byte `json:"-"`
}

func (Connection) String() string     { return "[private connector configuration]" }
func (c Connection) GoString() string { return c.String() }

// Status is private to the authenticated initiating admin. URL includes a
// short-lived user code. Do not log, persist or expose it on an HTTP panel.
type Status struct {
	Stage string   `json:"stage"`
	URL   string   `json:"url,omitempty"`
	Email string   `json:"email,omitempty"`
	Zones []string `json:"zones,omitempty"`
	Code  string   `json:"code,omitempty"`
}

func (Status) String() string     { return "[private setup progress]" }
func (s Status) GoString() string { return s.String() }

var (
	busy           atomic.Bool
	errUnavailable = errors.New("cloud setup unavailable")
	errSelection   = errors.New("cloud setup selection rejected")
)

// Flow owns a single grant. All exported methods are safe for concurrent use.
type Flow struct {
	mu       sync.Mutex
	current  Status
	selected chan string
	cancel   context.CancelFunc
	done     chan struct{}
}

func (*Flow) String() string     { return "[private setup task]" }
func (f *Flow) GoString() string { return f.String() }

type grant struct {
	token []byte
	close func() bool
}
type loginFunc func(context.Context, Config, *http.Client, func(string)) (grant, string)

// Start runs only after the administrator explicitly starts setup over the
// authenticated channel. The context must cover the whole setup, including
// user interaction. Call Cancel on loss of that authority, and wait for Done.
func Start(ctx context.Context, cfg Config) (*Flow, error) {
	if !supported() {
		return nil, errUnavailable
	}
	// A dedicated transport avoids process proxy variables, shared cookies,
	// implicit redirect handling and reuse of a browser's login state.
	client := &http.Client{
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, MaxIdleConns: 4, IdleConnTimeout: 20 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return start(ctx, cfg, client, login)
}

func start(ctx context.Context, cfg Config, client *http.Client, signIn loginFunc) (*Flow, error) {
	if ctx == nil || ctx.Err() != nil || cfg.Install == nil || cfg.UID == 0 || cfg.GID == 0 ||
		cfg.UID >= 65534 || cfg.GID >= 65534 || !busy.CompareAndSwap(false, true) {
		return nil, errUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	f := &Flow{current: Status{Stage: "preparing"}, selected: make(chan string, 1), cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(f.done)
		defer busy.Store(false)
		defer cancel()
		defer client.CloseIdleConnections()
		code, clean := f.run(ctx, cfg, client, signIn)
		switch {
		case !clean && code == "":
			f.set(Status{Stage: "ready", Code: "cleanup"})
		case !clean:
			f.set(Status{Stage: "failed", Code: "cleanup"})
		case code == "":
			f.set(Status{Stage: "ready"})
		case code != "cleanup" && errors.Is(ctx.Err(), context.Canceled):
			f.set(Status{Stage: "canceled"})
		default:
			f.set(Status{Stage: "failed", Code: code})
		}
	}()
	return f, nil
}

func (f *Flow) Status() Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.current
	s.Zones = slices.Clone(s.Zones)
	return s
}

func (f *Flow) set(s Status) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.current = s
}

// Select confirms one of the exact, account-bound zone names just displayed.
// No account, hostname, email, redirect address or API identifier is accepted.
func (f *Flow) Select(zone string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.current.Stage != "choose" || !slices.Contains(f.current.Zones, zone) {
		return errSelection
	}
	f.current = Status{Stage: "applying"}
	f.selected <- zone
	return nil
}

func (f *Flow) Cancel()               { f.cancel() }
func (f *Flow) Done() <-chan struct{} { return f.done }

func (f *Flow) run(ctx context.Context, cfg Config, client *http.Client, signIn loginFunc) (code string, clean bool) {
	auth, code := signIn(ctx, cfg, client, func(link string) { f.set(Status{Stage: "authorize", URL: link}) })
	defer clear(auth.token)
	clean = true
	if auth.close != nil {
		defer func() { clean = auth.close() }()
	}
	if code != "" {
		return code, clean
	}
	if !safeBearer(auth.token) {
		return "authorize", clean
	}
	f.set(Status{Stage: "preparing"})
	api := &cloud{client: client, token: auth.token}
	email, code := api.owner(ctx)
	if code != "" {
		return code, clean
	}
	zones, code := api.zones(ctx)
	if code != "" {
		return code, clean
	}
	choices := make([]string, 0, len(zones))
	for name := range zones {
		choices = append(choices, name)
	}
	slices.Sort(choices)
	f.set(Status{Stage: "choose", Email: email, Zones: choices})
	select {
	case name := <-f.selected:
		if ctx.Err() != nil {
			return "authorize", clean
		}
		return api.provision(ctx, cfg, zones[name], email), clean
	case <-ctx.Done():
		return "authorize", clean
	}
}
