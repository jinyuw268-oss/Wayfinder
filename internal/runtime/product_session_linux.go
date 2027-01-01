//go:build linux

package runtime

import (
	"context"
	"crypto/tls"
	json "encoding/json/v2"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
	"wayfinder/internal/ports"
	"wayfinder/internal/remote"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/directnet"
	"wayfinder/internal/remote/productmaintenance"
	"wayfinder/internal/remote/producttelemetry"
	"wayfinder/internal/remote/readpreview"
	"wayfinder/internal/remote/recoveryfactor"
	"wayfinder/internal/remote/trustprep"
	"wayfinder/internal/settings"
	"wayfinder/internal/strictproxy"
)

// ProductFixedOwner is implemented only by a native owner able to bind the
// exact outbound and destination across the first I/O. No generic kernel
// route, selector or HTTP client is an implementation.
type ProductFixedOwner interface {
	ProductFixedDiagnostic(context.Context, string, *trustprep.Store) (*remote.ProductFixedDiagnosticProfile, *remote.DiagnosticAttestationOwner, error)
}

type productReadConfig struct {
	Action   readpreview.Action `json:"action"`
	LocalID  string             `json:"localId"`
	RemoteID string             `json:"remoteId"`
	Label    string             `json:"label"`
}

type productSessionConfig struct {
	PhoneSetup         bool                `json:"phoneSetup,omitzero"`
	HomeAlias          string              `json:"homeAlias,omitempty"`
	Origin             string              `json:"origin,omitempty"`
	ConnectorReadyPort int                 `json:"connectorReadyPort,omitempty"`
	Router             string              `json:"router"`
	Issuer             string              `json:"issuer"`
	Audience           string              `json:"audience"`
	DirectDNS          string              `json:"directDNS,omitempty"`
	Listen             string              `json:"listen"`
	State              string              `json:"state"`
	Pin                string              `json:"pin"`
	Reads              []productReadConfig `json:"reads"`
	Strict             *struct {
		ApprovalFile string                             `json:"approvalFile"`
		Grants       []remote.ProductStrictPreviewGrant `json:"grants"`
	} `json:"strictWrite"`
	FixedDiagnostic bool                     `json:"fixedDiagnostic"`
	FixedApproval   string                   `json:"fixedApproval,omitempty"`
	IngressUID      int                      `json:"ingressUid,omitempty"`
	Console         *productConsoleConfig    `json:"console,omitempty"`
	Maintenance     *productOperationsConfig `json:"maintenance,omitempty"`
	Replacement     bool                     `json:"deviceReplacement,omitempty"`
	WebKey          *productWebKeyConfig     `json:"webKeyRecovery,omitempty"`
	Recovery        *struct {
		Issuer string `json:"issuerId"`
		Public string `json:"publicKey"`
	} `json:"independentRecovery,omitempty"`
}

// The administrator supplies the exact public origin. A browser Host or
// forwarding header is never an input to the phone's trusted binding.
var ownerPairOrigin = regexp.MustCompile(`^https://(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)

func parseProductSessionConfig(data []byte) (*productSessionConfig, error) {
	var c productSessionConfig
	if len(data) > maxStrictWriteGraph || json.Unmarshal(data, &c, json.RejectUnknownMembers(true)) != nil || c.IngressUID < 0 || c.IngressUID > 1<<30 ||
		!strictWriteOpaque.MatchString(c.Router) || !strictWriteAudience.MatchString(c.Pin) ||
		!filepath.IsAbs(c.State) || filepath.Clean(c.State) != c.State || c.State == "/" || len(c.Reads) > 64 {
		return nil, changeplan.ErrInvalid
	}
	if !c.validWebKey() {
		return nil, changeplan.ErrInvalid
	}
	if c.HomeAlias != "" && (!productMemberLabel.MatchString(c.HomeAlias) || strings.TrimSpace(c.HomeAlias) != c.HomeAlias || len(c.HomeAlias) > 96) {
		return nil, changeplan.ErrInvalid
	}
	if c.Origin != "" && (len(c.Origin) > 180 || !ownerPairOrigin.MatchString(c.Origin) ||
		strings.HasSuffix(c.Origin, ".cloudflareaccess.com") || c.Origin == "https://cloudflareaccess.com") {
		return nil, changeplan.ErrInvalid
	}
	// A phone's read scope is keyed by remote ID, independently of action.
	// Reject aliases shared by different objects before opening the authority.
	seen := map[string]bool{"catalog": true}
	for _, ref := range c.Reads {
		if seen[ref.RemoteID] {
			return nil, changeplan.ErrInvalid
		}
		seen[ref.RemoteID] = true
	}
	host, port, err := net.SplitHostPort(c.Listen)
	n, parse := strconv.Atoi(port)
	if err != nil || host != "127.0.0.1" || parse != nil || n < 1024 || n > 65535 || strconv.Itoa(n) != port {
		return nil, changeplan.ErrInvalid
	}
	if p := c.ConnectorReadyPort; p != 0 && (p < 1024 || p > 65535 || p == n || c.Console == nil && !c.PhoneSetup || c.Console != nil && p == c.Console.Port) {
		return nil, changeplan.ErrInvalid
	}
	if c.PhoneSetup && !c.validPhoneSetup() {
		return nil, changeplan.ErrInvalid
	}
	if opt := c.Strict; opt != nil && (!filepath.IsAbs(opt.ApprovalFile) || filepath.Clean(opt.ApprovalFile) != opt.ApprovalFile || len(opt.Grants) == 0 || len(opt.Grants) > 64) {
		return nil, changeplan.ErrInvalid
	}
	return &c, nil
}

// The read label, preview and transaction must describe the same terminal.
// A write approval without a corresponding scoped preview is not usable.
func (c *productSessionConfig) approvedGraph(raw []byte) (*strictWriteGraph, []productmaintenance.Target, error) {
	if c.Strict == nil {
		return nil, nil, changeplan.ErrOff
	}
	g, err := parseStrictWriteGraph(raw)
	if err != nil {
		return nil, nil, err
	}
	targets, _, err := previewProvision(raw)
	if err != nil {
		return nil, nil, err
	}
	allowed := make(map[string]string)
	for _, r := range c.Reads {
		if r.Action == readpreview.ListTerminals {
			allowed[r.RemoteID] = r.LocalID
		}
	}
	bound := make(map[string]bool)
	for n, t := range targets {
		if allowed[t.RemoteID] != t.LocalID || len(t.Choices) != len(g.targets[n].Choices) {
			return nil, nil, changeplan.ErrInvalid
		}
		for _, choice := range t.Choices {
			if !choice.Valid() {
				return nil, nil, changeplan.ErrInvalid
			}
		}
		bound[t.RemoteID] = true
	}
	for _, rule := range c.Strict.Grants {
		for _, target := range rule.Targets {
			if !bound[target] {
				return nil, nil, changeplan.ErrInvalid
			}
		}
	}
	return &g, targets, nil
}

type productSessionModule struct{ close func() error }

func init() {
	m := &productSessionModule{}
	ports.RegisterModule(ports.Module{Name: "remote-product-sessions", Order: ports.OrderIntegration + 22, Start: m.start, Stop: m.stop})
}

func (m *productSessionModule) start(ctx context.Context, env *ports.Env) error {
	if os.Getenv("WAYFINDER_PRODUCT_SESSIONS") != "1" {
		cleanupDormantPhoneSetup()
		return nil
	}
	start := startProductSession
	if os.Getenv("WAYFINDER_PHONE_LAN") != "" {
		start = startPhoneOwner
	}
	close, err := start(ctx, env, os.Getenv("WAYFINDER_PRODUCT_SESSION_CONFIG"))
	if err != nil {
		logger := env.Logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.Warn("product remote session unavailable; check private provisioning, authority and guard")
		return nil
	}
	m.close = close
	return nil
}
func (m *productSessionModule) stop(context.Context) error {
	if m.close == nil {
		return nil
	}
	fn := m.close
	m.close = nil
	return fn()
}

func startProductSession(ctx context.Context, env *ports.Env, path string) (func() error, error) {
	return startSessionOwner(ctx, env, path, nil)
}

func startSessionOwner(ctx context.Context, env *ports.Env, path string, phone *phoneOwner) (func() error, error) {
	if os.Geteuid() != 0 || env == nil || env.Hub == nil || ctx == nil || ctx.Err() != nil {
		return nil, changeplan.ErrOff
	}
	raw, err := readRemoteOwnerFile(path)
	if err != nil {
		return nil, err
	}
	c, err := parseProductSessionConfig(raw)
	if err != nil {
		return nil, err
	}
	if c.PhoneSetup != (phone != nil) || phone != nil && (path != directnet.OwnerFile || c.Pin != phone.pin || c.IngressUID != int(phone.accounts.Ingress)) {
		return nil, changeplan.ErrOff
	}
	if path == directnet.OwnerFile {
		if c.IngressUID == 0 || c.State != "/etc/wayfinder-remote-product/state" || c.Console == nil && phone == nil {
			return nil, changeplan.ErrOff
		}
		if c.Listen != "127.0.0.1:24876" {
			return nil, changeplan.ErrOff
		}
		if _, err := os.Lstat("/etc/wayfinder-remote-product/upgrade.pending"); !os.IsNotExist(err) {
			return nil, changeplan.ErrOff
		}
	}
	store, err := ports.Lookup[settings.Store](env.Hub)
	if err != nil {
		return nil, err
	}
	trustDir := filepath.Join(c.State, "trust")
	for _, dir := range []string{c.State, trustDir} {
		fd, err := openStrictWriteOwnerDirectory(dir, true)
		if err != nil {
			return nil, err
		}
		unix.Close(fd)
	}
	trust, err := trustprep.Open(trustDir)
	if err != nil {
		return nil, err
	}
	life, cancel := context.WithCancel(ctx)
	p := &productSessionStart{productSessionConfig: c, packaged: path == directnet.OwnerFile, clean: []func() error{trust.Close},
		opt:   remote.ProductReadOptions{Explicit: true, Trust: trust, Replacement: c.Replacement, Observations: &remote.IsolatedReadObservations{}},
		admin: productOwnerAdmin{trust: trust, router: c.Router, origin: c.Origin, pin: c.Pin, identity: filepath.Join(c.State, "router-identity")}}
	p.admin.samples = p.opt.Observations
	var once sync.Once
	var end error
	closeAll := func() error {
		once.Do(func() {
			cancel()
			for i := len(p.clean) - 1; i >= 0; i-- {
				end = errors.Join(end, p.clean[i]())
			}
		})
		return end
	}
	ok := false
	defer func() {
		if !ok {
			_ = closeAll()
		}
	}()
	// No network listener, identity check or optional source precedes rollback.
	p.recoverJournals(life, env.Hub)
	var cancelAuth func()
	if phone != nil {
		cancelAuth, err = remote.BindRouterAuthentication(life, cancel, store, trust, phone.monitor)
	} else {
		cancelAuth, err = remote.BindProductAuthentication(life, cancel, store, trust)
	}
	if err != nil {
		return nil, err
	}
	p.clean = append(p.clean, func() error { cancelAuth(); return nil })
	ready := new(atomic.Pointer[productOwnerAdmin])
	localAdmin := p.admin
	localAdmin.ready = ready
	localAdmin.unavailable = []string{"starting"}

	owner, err := listenProductSocket(filepath.Join(c.State, "control.sock"), 0)
	if err != nil {
		return nil, err
	}
	// The authority lock is held across publication and shutdown.
	p.clean = append(p.clean, func() error {
		e := owner.Close()
		if errors.Is(e, net.ErrClosed) {
			return nil
		}
		return e
	})
	newServer := func(h http.Handler) *http.Server {
		return &http.Server{Handler: h, BaseContext: func(net.Listener) context.Context { return life },
			MaxHeaderBytes: 24 << 10, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 12 * time.Second, IdleTimeout: 8 * time.Second,
			ErrorLog: log.New(io.Discard, "", 0)}
	}
	local := newServer(localAdmin)
	if c.Console != nil {
		console, err := newProductConsole(life, *c.Console, localAdmin, env.Hub)
		if err != nil {
			return nil, err
		}
		p.clean = append(p.clean, console)
	}
	local.ConnContext = ownerPeer
	local.SetKeepAlivesEnabled(false)
	p.clean = append(p.clean, local.Close)
	go func() { _ = local.Serve(owner); cancel() }()

	if path == "/etc/wayfinder-remote-product/owner.json" {
		account, e := readRemoteOwnerFile("/etc/wayfinder-remote-product/account.uid")
		if e != nil || string(account) != strconv.Itoa(c.IngressUID)+"\n" {
			p.fail("ingress")
		}
	}
	if server := p.prepareRemote(life, env); server != nil {
		var ln net.Listener
		if c.IngressUID != 0 {
			ln, err = productIngressListener(c.IngressUID)
		} else {
			ln, err = net.Listen("tcp4", c.Listen)
		}
		if err != nil {
			p.fail("ingress")
		} else {
			sessions := newServer(server)
			if c.IngressUID != 0 {
				sessions.ConnContext = ingressContext(c.IngressUID)
				sessions.Handler = authenticatedIngress(server)
			}
			p.clean = append(p.clean, sessions.Close)
			go func() { _ = sessions.Serve(ln); cancel() }()
		}
	}
	if life.Err() != nil {
		return nil, life.Err()
	}
	// Publish the completed snapshot once. Local requests during startup can
	// inspect the authority or withdraw access, but cannot issue new grants.
	if phone != nil {
		if len(p.admin.unavailable) != 0 || trust.ResumeEnrolledService() != nil || !phone.owner.CompareAndSwap(nil, &p.admin) {
			return nil, changeplan.ErrUnavailable
		}
		p.clean = append(p.clean, func() error { phone.owner.CompareAndSwap(&p.admin, nil); return nil })
	}
	ready.Store(&p.admin)
	ok = true
	go func() { <-life.Done(); _ = closeAll() }()
	return closeAll, nil
}

type productSessionStart struct {
	*productSessionConfig
	packaged bool
	admin    productOwnerAdmin
	opt      remote.ProductReadOptions
	graph    *strictWriteGraph
	approval []byte
	ops      *productOperations
	journal  *remote.ProductOperationJournal
	verifier atomic.Pointer[remote.Access]
	clean    []func() error
}

func (p *productSessionStart) fail(dependency string) {
	p.admin.unavailable = append(p.admin.unavailable, dependency)
}

func (p *productSessionStart) recoverJournals(ctx context.Context, hub *ports.Hub) {
	if p.Strict != nil {
		raw, err := readRemoteOwnerFile(p.Strict.ApprovalFile)
		graph, parseErr := parseStrictWriteGraph(raw)
		if err != nil || parseErr != nil {
			p.fail("strictJournal")
		} else {
			p.graph, p.approval = &graph, raw
			writer, err := openProductStrictWrite(ctx, ProductStrictWriteOptions{Explicit: true, Hub: hub, Trust: p.opt.Trust,
				RouterID: p.Router, JournalDir: filepath.Join(p.State, "strict-journal")}, p.graph, &p.verifier)
			if err != nil {
				p.fail("strictJournal")
			} else {
				p.opt.StrictWriteExplicit, p.opt.StrictWrite = true, writer
				p.admin.strictRejections = writer.ReadRejectionsLocally
				p.clean = append(p.clean, writer.Close)
			}
		}
	}
	if p.Maintenance == nil {
		return
	}
	ops, err := p.prepareOperations(ctx, hub, p.graph)
	if err != nil {
		p.fail("operations")
		return
	}
	p.ops = ops
	p.clean = append(p.clean, ops.Close)
	open := remote.OpenProductOperationJournal
	if p.PhoneSetup {
		open = remote.OpenEnrolledSelectorJournal
	}
	journal, stop, err := open(ctx, p.Router, p.opt.Trust, ops, p.Maintenance.Grants, filepath.Join(p.State, "operations"))
	if err != nil {
		p.fail("journal")
		return
	}
	p.journal = journal
	p.admin.operationRejections = journal.ReadRejectionsLocally
	p.clean = append(p.clean, stop)
}

func productSessionIdentity(identity, expected string) (tls.Certificate, error) {
	keys, pin, err := checkedProductIdentity(identity)
	if err != nil || pin != expected {
		return tls.Certificate{}, changeplan.ErrStore
	}
	return keys, nil
}

func checkedProductIdentity(identity string) (tls.Certificate, string, error) {
	fd, err := openStrictWriteOwnerDirectory(identity, true)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	unix.Close(fd)
	for _, name := range []string{"router-p0-cert.pem", "router-p0-key.pem"} {
		data, err := readRemoteOwnerFile(filepath.Join(identity, name))
		clear(data)
		if err != nil {
			return tls.Certificate{}, "", changeplan.ErrStore
		}
	}
	return remote.LoadIdentity(identity)
}

func (c *productSessionConfig) productAccess() (*remote.Access, error) {
	if !strictWriteAudience.MatchString(c.Audience) {
		return nil, changeplan.ErrInvalid
	}
	return remote.NewAccess(c.Issuer, c.Audience)
}

func (p *productSessionStart) prepareReads(ctx context.Context, h *ports.Hub) error {
	if len(p.Reads) == 0 {
		return changeplan.ErrInvalid
	}
	var refs []readpreview.ApprovedObject
	for _, r := range p.Reads {
		refs = append(refs, readpreview.ApprovedObject{Action: r.Action, LocalID: r.LocalID, RemoteID: r.RemoteID, Label: r.Label})
	}
	source, stop, err := producttelemetry.ProductSource(ctx, func(request context.Context) (producttelemetry.Snapshot, error) {
		return productSnapshot(ports.WithHub(request, h))
	}, refs)
	if err != nil {
		return err
	}
	p.clean = append(p.clean, stop)
	var checks *productExitChecks
	if p.ops != nil {
		for _, f := range p.Maintenance.Feeds {
			if source.IncludeApprovedFeed(f.Target) != nil {
				return changeplan.ErrDenied
			}
		}
		checks = &p.ops.checks
	}
	p.opt.Details = withHomeAlias(p.HomeAlias, productDetails(h, refs, checks))
	if port := p.admin.panelPort; port != 0 {
		p.opt.PanelResponding = func(ctx context.Context) bool {
			return ownerPanelHealth(ctx, port) == "responding"
		}
	}
	if p.ops != nil {
		p.opt.Details = p.ops.enrich(p.opt.Details)
	}
	p.opt.Source, p.admin.refs = source, refs
	return nil
}

func (p *productSessionStart) prepareRemote(life context.Context, env *ports.Env) *remote.Server {
	p.admin.preflight = &ownerPreflight{version: installedConnectorVersion}
	if p.PhoneSetup {
		p.admin.preflight.version = func(ctx context.Context) string {
			return connectorVersionIn(ctx, filepath.Dir(directnet.ConnectorPath))
		}
	}
	p.admin.panelPort = ownerPanelPort(os.Args[1:])
	keys, err := productSessionIdentity(p.admin.identity, p.Pin)
	if err != nil {
		p.fail("identity")
	}
	access, err := p.productAccess()
	if err != nil {
		p.fail("access")
	} else {
		p.admin.issuer, p.admin.audience = p.Issuer, p.Audience
		if p.packaged {
			n, e := directnet.Access(p.Issuer, p.DirectDNS)
			if e == nil {
				access, e = remote.NewAccessWithDialer(p.Issuer, p.Audience, n.DialContext)
			}
			if e != nil {
				access = nil
				p.fail("network")
			}
		}
		if access != nil {
			p.admin.preflight.checkKeys = access.CheckKeyEndpoint
		}
	}
	p.admin.connector, err = remote.NewConnectorReady(p.ConnectorReadyPort)
	if err != nil {
		p.fail("connector")
	}
	if p.prepareReads(life, env.Hub) != nil {
		p.fail("reads")
	}
	if p.ops != nil && p.ops.feeds != nil && p.ops.feeds.loadSources() != nil {
		p.fail("feeds")
	}
	if p.opt.StrictWrite != nil && p.preparePreview(life, env) != nil {
		p.fail("preview")
	}
	if p.prepareRecovery(life) != nil {
		p.fail("recovery")
	}
	if p.prepareFixed(life, env) != nil {
		p.fail("fixed")
	}
	if len(p.admin.unavailable) != 0 {
		return nil
	}
	server, err := remote.NewProductReadServer(access, keys, p.Router, p.opt)
	if err != nil || p.journal != nil && server.MountProductOperations(p.journal) != nil {
		p.fail("sessions")
		return nil
	}
	p.verifier.Store(access)
	p.admin.replacement, p.admin.recovery = p.Replacement, p.Recovery != nil || p.WebKey != nil
	if p.Maintenance != nil {
		p.admin.operations = p.Maintenance.Grants
	}
	return server
}

func (p *productSessionStart) preparePreview(life context.Context, env *ports.Env) error {
	_, targets, err := p.approvedGraph(p.approval)
	if err != nil {
		return err
	}
	inspect, err := strictproxy.NewProductMaintenanceBackend(ports.WithHub(life, env.Hub), strictproxy.ProductMaintenanceOptions{Explicit: true, Approvals: p.graph.approvals})
	if err != nil {
		return err
	}
	p.clean = append(p.clean, func() error { inspect.Close(); return nil })
	preview, err := productmaintenance.New(true, inspect, targets)
	if err != nil {
		return err
	}
	p.opt.StrictPreview, err = remote.NewScopedProductStrictPreviewWithCatalog(true, preview.Preview, preview.Catalog, p.Strict.Grants)
	if err != nil {
		return err
	}

	p.admin.grants = p.Strict.Grants
	return nil
}

func (p *productSessionStart) prepareRecovery(life context.Context) error {
	if p.WebKey != nil {
		closeFactor, err := p.mountWebKey(life, &p.opt)
		if err != nil {
			return err
		}
		p.clean = append(p.clean, closeFactor)
		return nil
	}
	if rec := p.Recovery; rec != nil {
		factor, e := recoveryfactor.NewProductRecoveryVerifier(true, recoveryfactor.ProductRecoveryProfile{
			AccessIssuer: p.Issuer, FactorIssuerID: rec.Issuer, FactorPublicKey: rec.Public, RouterID: p.Router,
		})
		if e != nil {
			return e
		}
		p.opt.Recovery = func(ctx context.Context, p trustprep.Principal, channel, assertion string) (remote.IndependentFactorEvidence, error) {
			at, err := factor.Verify(ctx, p, channel, assertion)
			if err != nil {
				return remote.IndependentFactorEvidence{}, err
			}
			return remote.IndependentFactorEvidence{Channel: channel, AccessIssuer: p.Issuer, AccessSubject: p.Subject, VerifiedAt: at}, nil
		}
	}
	return nil
}

func (p *productSessionStart) prepareFixed(life context.Context, env *ports.Env) error {
	if p.FixedDiagnostic {
		if p.FixedApproval != "" {
			if _, e := ports.Lookup[ProductFixedOwner](env.Hub); e == nil {
				return changeplan.ErrOff
			}
			native, e := launchNativeFixed(life, env.Paths.KernelBin, p.FixedApproval, p.Router)
			if e != nil {
				return e
			}
			p.clean = append(p.clean, native.close)
			ports.Provide[ProductFixedOwner](env.Hub, native)
		}
		owner, err := ports.Lookup[ProductFixedOwner](env.Hub)
		if err != nil {
			return changeplan.ErrOff
		}
		profile, registrar, err := owner.ProductFixedDiagnostic(life, p.Router, p.opt.Trust)
		if err != nil || profile == nil {
			return changeplan.ErrOff
		}
		var presence []*remote.DiagnosticAttestationOwner
		if registrar != nil {
			presence = append(presence, registrar)
		}
		p.opt.FixedDiagnostic, err = remote.NewProductFixedDiagnosticMount(true, p.Router, p.opt.Trust, profile, presence...)
		if err != nil {
			return err
		}
		p.admin.diagnostic = profile.Target
	}
	return nil
}
