package remote

import (
	"context"
	"crypto/ecdsa"
	"crypto/tls"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"wayfinder/internal/remote/productwrite"
	"wayfinder/internal/remote/trustprep"
)

type Server struct {
	Auth            AssertionVerifier
	Identity        tls.Certificate
	RouterID        string
	slot            chan struct{}
	now             func() time.Time
	proofTTL        time.Duration
	sessionTTL      time.Duration
	readChecks      *IsolatedReadObservations
	read            *isolatedRead
	pair            *trustprep.Store
	maint           *isolatedMaintenance
	events          bool
	replace         *isolatedReplacement
	recovery        *isolatedRecovery
	strictWrite     *productwrite.Service
	fixedDiagnostic *ProductFixedDiagnosticMount
	product         bool
}

func newServer(verify AssertionVerifier, c tls.Certificate, id string) *Server {
	return &Server{Auth: verify, Identity: c, RouterID: id, slot: make(chan struct{}, 8), now: time.Now,
		proofTTL: 15 * time.Second, sessionTTL: 5 * time.Minute}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.product || r.Method != http.MethodGet || r.URL.EscapedPath() != Path || r.URL.RawQuery != "" || r.URL.ForceQuery ||
		r.Header.Get("Origin") != "" {
		http.NotFound(w, r)
		return
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if (err != nil || !net.ParseIP(host).IsLoopback()) && !(s.product && s.acceptLocalIngress(r)) {
		http.NotFound(w, r)
		return
	}
	select {
	case s.slot <- struct{}{}:
		defer func() { <-s.slot }()
	default:
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	asserted := r.Header.Values("Cf-Access-Jwt-Assertion")
	if len(asserted) != 1 || !ident.MatchString(s.RouterID) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	p, err := s.Auth.Verify(r.Context(), asserted[0])
	if err != nil || !s.accessBefore(p.Expiry) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	s.readChecks.note(s.now(), false)
	options := &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled}
	offered := r.Header.Values("Sec-WebSocket-Protocol")
	protocol, wireName, acceptable := appProtocolOffer(offered)
	if !acceptable && s.product && s.maint.active() && s.maint.product != nil && len(offered) == 1 {
		for _, base := range []string{MaintenanceSubprotocol, CredentialStageSubprotocol, FeedStageSubprotocol} {
			if offered[0] == productProtocolPrefix+base[len("wayfinder-"):] {
				protocol, wireName, acceptable = base, offered[0], true
			}
		}
	}
	if !acceptable {
		http.NotFound(w, r)
		return
	}
	var maintenanceLifetime context.Context
	if wireName != "" {
		if !((protocol == ReadSubprotocol && s.read != nil) ||
			(protocol == PairSubprotocol && s.pair != nil) || (protocol == MaintenanceSubprotocol && s.maint.active()) ||
			(protocol == EventsSubprotocol && s.read != nil && s.events) ||
			(protocol == ProductStrictPreviewSubprotocol && s.product && s.read != nil && s.read.preview != nil) ||
			(protocol == ProductDeviceSubprotocol && s.product && s.read != nil && s.read.details != nil) ||
			(protocol == ProductFixedDiagnosticSubprotocol && s.product && s.read != nil && s.fixedDiagnostic.owns(s.RouterID, s.read.store)) ||
			(protocol == ProductStrictWriteSubprotocol && s.product && s.read != nil && s.strictWrite != nil &&
				s.strictWrite.OwnsAuthority(s.RouterID, s.read.store)) ||
			(protocol == CredentialStageSubprotocol && s.maint.active() && s.maint.stageEnabled) ||
			(protocol == FeedStageSubprotocol && s.maint.active() && s.maint.feedEnabled) ||
			(s.replace != nil && (protocol == ReplaceNewSubprotocol || protocol == ReplaceOldSubprotocol)) ||
			(s.recovery != nil && s.recovery.webKey == nil && protocol == RecoverySubprotocol) ||
			(s.product && s.recovery != nil && s.recovery.webKey != nil && protocol == ProductWebKeyRecoverySubprotocol)) {
			http.NotFound(w, r)
			return
		}
		switch protocol {
		case MaintenanceSubprotocol, CredentialStageSubprotocol, FeedStageSubprotocol:
			maintenanceLifetime = s.maint.lifetime
		case ProductStrictWriteSubprotocol:
			maintenanceLifetime = s.strictWrite.Lifetime()
		}
		options.Subprotocols = []string{wireName}
	}
	ws, err := websocket.Accept(w, r, options)
	if err != nil {
		return
	}
	if ws.Subprotocol() != wireName {
		_ = ws.CloseNow()
		return
	}
	// NetConn only reads binary data; TLS provides its own stream framing.
	life := min(p.Expiry.Sub(s.now()), s.sessionTTL)
	ctx, cancel := context.WithTimeout(r.Context(), life)
	defer cancel()
	defer ws.CloseNow()
	if maintenanceLifetime != nil {
		// The local controller and the remote client each own an independent
		// lifetime. Stopping either ends existing and in-flight writes.
		stopMaintenance := context.AfterFunc(maintenanceLifetime, cancel)
		defer stopMaintenance()
		if maintenanceLifetime.Err() != nil {
			return
		}
	}
	// Start the common clock/expiry fence before any pairing or recovery
	// exchange. Attach the scoped lease check once device proof succeeds.
	var leaseCheck atomic.Pointer[func() bool]
	go func() {
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				extra := leaseCheck.Load()
				if !s.accessBefore(p.Expiry) || (extra != nil && !(*extra)()) {
					cancel()
					_ = ws.CloseNow()
					return
				}
			}
		}
	}()
	link := websocket.NetConn(ctx, ws, websocket.MessageBinary)
	ws.SetReadLimit(64 << 10)
	key := tls.Config{Certificates: []tls.Certificate{s.Identity}, MinVersion: tls.VersionTLS13,
		MaxVersion: tls.VersionTLS13, SessionTicketsDisabled: true}
	inner := tls.Server(link, &key)
	limit := min(8*time.Second, life)
	until := time.Now().Add(limit)
	_ = inner.SetDeadline(until)
	handshake, stop := context.WithDeadline(ctx, until)
	err = inner.HandshakeContext(handshake)
	stop()
	if err != nil || !s.accessBefore(p.Expiry) {
		return
	}
	s.readChecks.noteHandshake(s.now())

	localPrincipal := trustprep.Principal{Issuer: p.Issuer, Subject: p.Subject, Expiry: p.Expiry}
	if protocol == RecoverySubprotocol || protocol == ProductWebKeyRecoverySubprotocol {
		s.recoverDevice(ctx, inner, localPrincipal)
		return
	}
	if protocol == ReplaceNewSubprotocol {
		s.replaceNew(ctx, inner, localPrincipal)
		return
	}
	if protocol == PairSubprotocol {
		s.pairDevice(ctx, inner, localPrincipal)
		return
	}
	useEvents := protocol == EventsSubprotocol
	useStrictPreview := protocol == ProductStrictPreviewSubprotocol
	useProductWrite := protocol == ProductStrictWriteSubprotocol
	useFixedDiagnostic := protocol == ProductFixedDiagnosticSubprotocol
	useRead := protocol == ReadSubprotocol || useEvents || useStrictPreview || useProductWrite || useFixedDiagnostic || protocol == ProductDeviceSubprotocol
	useCredentialStage := protocol == CredentialStageSubprotocol
	useFeedStage := protocol == FeedStageSubprotocol
	useMaintenance := protocol == MaintenanceSubprotocol || useCredentialStage || useFeedStage
	useReplace := protocol == ReplaceOldSubprotocol
	var scoped *trustprep.Store
	if useRead {
		scoped = s.read.store
	} else if useMaintenance {
		scoped = s.maint.local
	} else if useReplace {
		scoped = s.replace.store
	}
	var hello Hello
	if readFrame(inner, &hello) != nil || hello.ProtocolMajor != Version || !hexHash.MatchString(hello.DeviceID) || !s.accessBefore(p.Expiry) {
		return
	}
	if scoped == nil {
		return
	}
	var pub *ecdsa.PublicKey
	id := hello.DeviceID
	// Delay any disclosure of registration state until proof succeeds.
	grant, grantErr := scoped.PrepareDeviceProof(id, localPrincipal)
	if grantErr == nil {
		if parsed, keyID, e := publicKey(grant.PublicKey); e == nil && keyID == id {
			pub = parsed
		}
	}
	expires := minTime(p.Expiry, s.now().Add(s.proofTTL))
	_ = inner.SetDeadline(time.Now().Add(min(s.proofTTL, p.Expiry.Sub(s.now()))))
	ch := Challenge{Version, s.RouterID, id, randomID(18), fingerprint([]byte(p.Issuer + "\x00" + p.Subject)), randomID(32), timeField(expires)}
	var proof Proof
	if writeFrame(inner, ch) != nil || readFrame(inner, &proof) != nil ||
		!s.accessBefore(expires) || pub == nil || !verifyProof(ch, proof, pub) {
		return
	}
	var reader readSession
	local, err := scoped.PermitAfterChallenge(grant)
	if err != nil {
		refuseProven(inner, scoped, id, localPrincipal)
		return
	}
	if useRead {
		reader = readSession{s.read, local}
	}
	allowed := func() bool {
		if !s.accessBefore(p.Expiry) || ctx.Err() != nil {
			return false
		}
		if useProductWrite {
			return reader.current() && s.strictWrite.CanBeginOperation(local)
		}
		if useRead {
			return reader.current()
		}
		if useReplace {
			return scoped.AllowsLabSelfReplacement(local)
		}
		if useMaintenance {
			_, _, ok := scoped.LabMaintenanceLease(local)
			return ok && s.maint.active()
		}
		return false
	}
	if !allowed() {
		// Record only the initial, proved write request, never a lease poll.
		if s.product && (useProductWrite || useMaintenance) &&
			ctx.Err() == nil && maintenanceLifetime.Err() == nil && s.accessBefore(p.Expiry) {
			scoped.RecordWriteDenial(local)
		}
		return
	}
	leaseCheck.Store(&allowed)
	_ = inner.SetDeadline(time.Now().Add(min(life, 10*time.Second)))
	authUntil := minTime(s.now().Add(life), p.Expiry)
	if useReplace {
		s.replaceOld(ctx, inner, Ready{Version, 1, s.RouterID, ch.SessionID, timeField(authUntil), nil}, localPrincipal, local, allowed)
		return
	}
	if useFeedStage {
		s.maint.stageFeed(ctx, inner, Ready{Version, 1, s.RouterID, ch.SessionID, timeField(authUntil), nil}, local, allowed)
		return
	}
	if useCredentialStage {
		s.maint.stageCredential(ctx, inner, Ready{Version, 1, s.RouterID, ch.SessionID, timeField(authUntil), nil}, local, allowed)
		return
	}
	if useMaintenance {
		s.maint.run(ctx, inner, Ready{Version, 1, s.RouterID, ch.SessionID, timeField(authUntil), nil}, local, allowed)
		return
	}
	if useProductWrite {
		s.productStrictWrite(ctx, inner, Ready{Version, 1, s.RouterID, ch.SessionID, timeField(authUntil), nil},
			id, ch.IdentityHash, asserted[0], expires, local, allowed)
		return
	}
	if useFixedDiagnostic {
		s.runProductFixedDiagnostic(ctx, inner, Ready{Version, 1, s.RouterID, ch.SessionID, timeField(authUntil), nil},
			localPrincipal, id, ch.IdentityHash, local, allowed)
		return
	}
	if useStrictPreview {
		reader.productStrictPreview(ctx, inner, Ready{Version, 1, s.RouterID, ch.SessionID, timeField(authUntil), nil}, allowed)
		return
	}
	if useEvents {
		reader.events(ctx, inner, Ready{Version, 1, s.RouterID, ch.SessionID, timeField(authUntil), nil}, allowed,
			func(ctx context.Context) { _, _, _ = ws.Reader(ctx) })
		return
	}
	if protocol == ProductDeviceSubprotocol {
		reader.deviceCommand(ctx, inner, Ready{Version, 1, s.RouterID, ch.SessionID, timeField(authUntil), nil}, s.RouterID, pub, allowed)
		return
	}
	if useRead {
		var diagnosticHints []string
		if hint := s.fixedDiagnosticHint(ctx, localPrincipal, id, local, allowed); hint != "" {
			diagnosticHints = []string{hint}
		}
		if reader.run(ctx, inner, Ready{Version, 1, s.RouterID, ch.SessionID, timeField(authUntil), diagnosticHints}, allowed) {
			s.readChecks.note(s.now(), true)
		}
		return
	}
}

// refuseProven names the standing that denied a permit to a phone whose key
// proof has just verified. Any other denial closes without an explanation.
func refuseProven(wire *tls.Conn, store *trustprep.Store, id string, p trustprep.Principal) {
	current, err := store.PrepareDeviceProof(id, p)
	if err != nil || current.Standing == "" {
		return
	}
	standing := current.Standing
	if writeFrame(wire, Refusal{Version, "error", string(standing), standing != trustprep.DeviceRevoked}) == nil {
		_ = wire.CloseWrite()
	}
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
