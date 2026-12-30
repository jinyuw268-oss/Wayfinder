//go:build linux

package strictfield

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"wayfinder/internal/strictchecks"
)

// Each role is a different root-owned process. The private directory and
// every role's settings are provisioned by the operator, never by the panel.
type ObserverConfig struct {
	Device, IP, MAC, Zone, Target                        string
	HTTPS, STUN, DNS, Control, Intake                    netip.AddrPort
	Answer                                               netip.Addr
	AllowedExits                                         []netip.Addr
	ControlName, CertFile, KeyFile, CAFile, ClientSHA256 string
	// IPv6Policy is what the gateway expects of the device's IPv6: empty or
	// "block". Only the installed drop rules record that a block is in force.
	IPv6Policy string
}
type ObserverOperation func(context.Context, string, json.RawMessage) (any, error)
type packet struct {
	Version         int
	Role, Operation string
	Nonce           [16]byte
	Body            json.RawMessage
}

var fieldLabel = regexp.MustCompile("^[a-f0-9]{32}$")
var safeDevice = regexp.MustCompile("^[a-zA-Z0-9_-]{1,48}$")
var roundID = regexp.MustCompile("^[A-Za-z0-9_-]{32}$")

func PrivateSettings(file string, dst any) error {
	info, e := os.Lstat(file)
	if e != nil || !filepath.IsAbs(file) || !privateFile(info, 0) || info.Size() > 32768 {
		return errObserver
	}
	raw, e := os.ReadFile(file)
	if e != nil || !onlyJSON(raw, dst) {
		return errObserver
	}
	return nil
}

func ServeObserver(ctx context.Context, dir, role string, fn ObserverOperation) error {
	switch role {
	case "gateway", "endpoint", "intake", "pair-review", "pair-witness", "drills":
	default:
		return errObserver
	}
	info, e := os.Lstat(dir)
	real, e2 := filepath.EvalSymlinks(dir)
	if e != nil || e2 != nil || !filepath.IsAbs(dir) || real != dir || !privateFile(info, os.ModeDir) || fn == nil || os.Geteuid() != 0 {
		return errObserver
	}
	path := filepath.Join(dir, role+".sock")
	l, e := net.ListenUnix("unixpacket", &net.UnixAddr{Name: path, Net: "unixpacket"})
	if e != nil {
		return errObserver
	}
	defer l.Close()
	if os.Chmod(path, 0600) != nil {
		return errObserver
	}
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	sem := make(chan struct{}, 8)
	for {
		conn, e := l.AcceptUnix()
		if e != nil {
			return errObserver
		}
		select {
		case sem <- struct{}{}:
		default:
			conn.Close()
			continue
		}
		go func() {
			defer func() { <-sem }()
			defer conn.Close()
			raw, e := conn.SyscallConn()
			if e != nil {
				return
			}
			var cred *unix.Ucred
			if raw.Control(func(fd uintptr) { cred, _ = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }) != nil || cred == nil || cred.Uid != 0 || cred.Pid <= 1 || int(cred.Pid) == os.Getpid() {
				return
			}
			if conn.SetDeadline(time.Now().Add(1500*time.Millisecond)) != nil {
				return
			}
			buf := make([]byte, 32769)
			defer clear(buf)
			n, e := conn.Read(buf)
			var p packet
			if e != nil || n <= 0 || n > 32768 || !onlyJSON(buf[:n], &p) || p.Role != role || p.Nonce == ([16]byte{}) || p.Version != 1 {
				return
			}
			var out any
			if p.Operation == "identify" {
				out = struct{ Role string }{role}
			} else {
				wait := 1400 * time.Millisecond
				if role == "pair-review" {
					wait = 59 * time.Second
				}
				if role == "pair-witness" {
					wait = 3400 * time.Millisecond
				}
				if conn.SetDeadline(time.Now().Add(wait)) != nil {
					return
				}
				call, cancel := context.WithTimeout(ctx, wait)
				defer cancel()
				out, e = fn(call, p.Operation, p.Body)
				if e != nil || out == nil || call.Err() != nil {
					return
				}
			}
			p.Body, e = json.Marshal(out)
			if e != nil {
				return
			}
			reply, e := json.Marshal(p)
			if e != nil || len(reply) > 32768 {
				return
			}
			defer clear(reply)
			_, _ = conn.Write(reply)
		}()
	}
}

func (c ObserverConfig) tls(server bool) (*tls.Config, error) {
	key, e := os.Lstat(c.KeyFile)
	if e != nil || !privateFile(key, 0) {
		return nil, errObserver
	}
	cert, e := tls.LoadX509KeyPair(c.CertFile, c.KeyFile)
	if e != nil {
		return nil, errObserver
	}
	pem, e := os.ReadFile(c.CAFile)
	roots := x509.NewCertPool()
	if e != nil || !roots.AppendCertsFromPEM(pem) {
		return nil, errObserver
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, NextProtos: []string{"http/1.1"}}
	if !server {
		if c.ControlName == "" {
			return nil, errObserver
		}
		cfg.RootCAs, cfg.ServerName = roots, c.ControlName
		return cfg, nil
	}
	if len(c.ClientSHA256) != 64 {
		return nil, errObserver
	}
	cfg.ClientAuth, cfg.ClientCAs = tls.RequireAndVerifyClientCert, roots
	cfg.VerifyConnection = func(s tls.ConnectionState) error {
		if len(s.VerifiedChains) == 0 || len(s.PeerCertificates) == 0 {
			return errObserver
		}
		sum := sha256.Sum256(s.PeerCertificates[0].Raw)
		if hex.EncodeToString(sum[:]) != c.ClientSHA256 {
			return errObserver
		}
		return nil
	}
	return cfg, nil
}
func privateHTTP(ctx context.Context, addr netip.AddrPort, cfg *tls.Config, handler http.Handler) error {
	if !addr.IsValid() || addr.Port() == 0 || addr.Addr().IsUnspecified() || cfg == nil {
		return errObserver
	}
	l, e := net.ListenTCP("tcp", net.TCPAddrFromAddrPort(addr))
	if e != nil {
		return errObserver
	}
	defer l.Close()
	server := &http.Server{Handler: handler, ReadTimeout: 4 * time.Second, WriteTimeout: 4 * time.Second, IdleTimeout: 4 * time.Second, MaxHeaderBytes: 4096}
	server.SetKeepAlivesEnabled(false)
	stop := context.AfterFunc(ctx, func() { server.Close() })
	defer stop()
	return server.Serve(tls.NewListener(l, cfg))
}

type enrollments struct {
	mu   sync.Mutex
	rows map[lookup]stamp
}

func (s *enrollments) resolve(q lookup, insert *stamp) (stamp, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rows == nil {
		s.rows = make(map[lookup]stamp)
	}
	now := time.Now()
	for k := range s.rows {
		if !now.Before(checkedTime(k.Run.Deadline)) {
			delete(s.rows, k)
		}
	}
	row, found := s.rows[q]
	if insert == nil {
		return row, found
	}
	a, b := checkedTime(q.Run.StartedAt), checkedTime(q.Run.Deadline)
	if found || insert.Query != q || len(s.rows) >= 32 || !roundID.MatchString(q.Run.RunID) || !fieldLabel.MatchString(q.Run.TargetID) || q.Run.Environment != strictchecks.Field || q.Owner == ([32]byte{}) || insert.Ticket == ([32]byte{}) || insert.Ingress == ([16]byte{}) || insert.Seen.Before(a) || insert.Seen.After(now) || !now.Before(b) || b.Sub(a) > strictchecks.MaxWindow {
		return stamp{}, false
	}
	for k := range s.rows {
		if k.Run.RunID == q.Run.RunID {
			return stamp{}, false
		}
	}
	s.rows[q] = *insert
	return *insert, true
}

type ingressRequest struct {
	Owner                   [32]byte
	Device, Node            string
	Config, Instance, Lease uint64
}

type deviceEnrollment struct {
	Device string
	Stamp  stamp
}

func (c ObserverConfig) enrollment(raw json.RawMessage) (stamp, bool) {
	var request deviceEnrollment
	if !onlyJSON(raw, &request) || !safeDevice.MatchString(c.Device) || request.Device != c.Device || request.Stamp.Query.Target != c.Target {
		return stamp{}, false
	}
	return request.Stamp, true
}

type ingressReply struct {
	Owner   [32]byte
	Ingress [16]byte
	Until   time.Time
}
type endpointReply struct {
	HTTPS, STUN, DNS    stamp
	HTTPSExit, STUNExit netip.Addr
	DomainLabel         string
}
type fileReply struct {
	Stamp  stamp
	Digest [32]byte
}

// The protected first-hop check requires the same named device namespace
// and a current IP/MAC entry. A neighbor lookup never sends a probe.
func (c ObserverConfig) firstHop(ctx context.Context) (string, os.FileInfo, bool) {
	if !safeDevice.MatchString(c.Device) {
		return "", nil, false
	}
	ip, e := netip.ParseAddr(c.IP)
	mac, e2 := net.ParseMAC(c.MAC)
	if e != nil || e2 != nil || !ip.Is4() || len(mac) != 6 {
		return "", nil, false
	}
	for _, prefix := range []string{"wfsp-", "wfpp-"} {
		name := prefix + c.Device
		file := filepath.Join("/run/netns", name)
		ns, e := os.Stat(file)
		if e != nil {
			continue
		}
		raw, e := exec.CommandContext(ctx, "ip", "-j", "-n", name, "neigh", "show", "to", ip.String(), "dev", "wfslan").Output()
		var rows []struct {
			Dst, LLAddr string
			State       []string
		}
		if e != nil || json.Unmarshal(raw, &rows) != nil || len(rows) != 1 || rows[0].Dst != ip.String() || !strings.EqualFold(rows[0].LLAddr, mac.String()) || len(rows[0].State) != 1 || rows[0].State[0] != "REACHABLE" {
			return "", nil, false
		}
		again, e := os.Stat(file)
		return name, ns, e == nil && os.SameFile(ns, again)
	}
	return "", nil, false
}

// ipv6Evidence records a block only from installed rules. A required block
// whose rules are gone is a contradiction; unread rules are no evidence.
func ipv6Evidence(expected string, dropped, read bool) (strictchecks.IPv6Expectation, strictchecks.PathFact) {
	switch {
	case read && dropped:
		return strictchecks.IPv6PolicyBlock, strictchecks.PathYes
	case read && expected == "block":
		return strictchecks.IPv6PolicyBlock, strictchecks.PathNo
	}
	return strictchecks.IPv6PolicyUnknown, strictchecks.PathUnknown
}

func gatewayObserver(ctx context.Context, c ObserverConfig, dir string) (ObserverOperation, error) {
	if c.IPv6Policy != "" && c.IPv6Policy != "block" {
		return nil, errObserver
	}
	peers, e := OpenPeers(ctx, dir, "endpoint", "intake")
	if e != nil {
		return nil, e
	}
	var mu sync.Mutex
	var owned os.FileInfo
	var live ingressReply
	var enrolled enrollments
	return func(ctx context.Context, op string, raw json.RawMessage) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		name, ns, ok := c.firstHop(ctx)
		if !ok {
			live = ingressReply{}
			return nil, errObserver
		}
		if op == "ingress" {
			var q ingressRequest
			if !onlyJSON(raw, &q) || q.Device != c.Device || q.Owner == ([32]byte{}) || q.Lease == 0 || q.Instance == 0 || q.Config == 0 {
				return nil, errObserver
			}
			if q.Owner != live.Owner || owned == nil || !os.SameFile(owned, ns) || !time.Now().Before(live.Until) {
				rand.Read(live.Ingress[:])
			}
			owned = ns
			live.Owner = q.Owner
			live.Until = time.Now().UTC().Add(20 * time.Second)
			return live, nil
		}
		if owned == nil || !os.SameFile(owned, ns) || !time.Now().Before(live.Until) {
			return nil, errObserver
		}
		switch op {
		case "arm":
			var s stamp
			if !onlyJSON(raw, &s) || s.Query.Owner != live.Owner || s.Query.Target != c.Target || s.Ingress != live.Ingress {
				return nil, errObserver
			}
			original := s
			s.Seen = time.Now().UTC()
			if _, ok := enrolled.resolve(s.Query, &s); !ok {
				return nil, errObserver
			}
			for _, role := range []string{"endpoint", "intake"} {
				var reply stamp
				if peers[role].Call(ctx, "enroll", deviceEnrollment{c.Device, s}, &reply) != nil || reply != s {
					return nil, errObserver
				}
			}
			return original, nil
		case "path":
			var q lookup
			if !onlyJSON(raw, &q) {
				return nil, errObserver
			}
			s, ok := enrolled.resolve(q, nil)
			var proof endpointReply
			if !ok || s.Ingress != live.Ingress || s.Query.Owner != live.Owner || peers["endpoint"].Call(ctx, "endpoint", q, &proof) != nil || proof.HTTPS.Ticket != s.Ticket || proof.HTTPS.Ingress != s.Ingress || proof.HTTPS.Query != q || !fieldLabel.MatchString(proof.DomainLabel) {
				return nil, errObserver
			}
			mac, e := net.ParseMAC(c.MAC)
			if e != nil {
				return nil, errObserver
			}
			dropped, read := IPv6Dropped(ctx, name, mac.String())
			policy, drop := ipv6Evidence(c.IPv6Policy, dropped, read)
			return struct {
				Stamp    stamp
				Sampled  time.Time
				FirstHop strictchecks.PathFact
				Name     string
				IPv6     strictchecks.IPv6Expectation
				IPv6Drop strictchecks.PathFact
			}{s, s.Seen, strictchecks.PathYes, proof.DomainLabel + "." + c.Zone, policy, drop}, nil
		}
		return nil, errObserver
	}, nil
}

func intakeObserver(ctx context.Context, c ObserverConfig, dir string) (ObserverOperation, error) {
	peers, e := OpenPeers(ctx, dir, "endpoint")
	if e != nil {
		return nil, e
	}
	cfg, e := c.tls(true)
	if e != nil {
		return nil, e
	}
	var mu sync.Mutex
	var pending enrollments
	var accepted fileReply
	var acceptedProof endpointReply
	var latest stamp
	consumed := make(map[lookup]bool)
	handle := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deny := func() { http.Error(w, "unavailable", 403) }
		if r.TLS == nil {
			deny()
			return
		}
		remote, e := netip.ParseAddrPort(r.RemoteAddr)
		if e != nil || remote.Addr().Unmap().String() != c.IP {
			deny()
			return
		}
		// An authenticated terminal can read only public metadata already
		// enrolled for its device, never choose a run, peer, or destination.
		if r.Method == "GET" && r.URL.RequestURI() == "/v1/round" && r.ContentLength == 0 {
			mu.Lock()
			defer mu.Unlock()
			q := latest.Query
			if _, valid := pending.resolve(q, nil); !valid || consumed[q] || latest.Ticket == ([32]byte{}) {
				deny()
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			_ = json.NewEncoder(w).Encode(struct {
				Format string `json:"format"`
				strictchecks.Run
			}{"wayfinder-strict-round-v1", q.Run})
			return
		}
		if r.Method != "POST" || r.URL.RequestURI() != "/v1/terminal" {
			deny()
			return
		}
		raw, e := io.ReadAll(io.LimitReader(r.Body, strictchecks.MaxImportBytes+1))
		defer clear(raw)
		if e != nil || len(raw) == 0 || len(raw) > strictchecks.MaxImportBytes {
			deny()
			return
		}
		report, e := strictchecks.ParseTerminal(bytes.NewReader(raw))
		if e != nil || report.Environment != strictchecks.Field {
			deny()
			return
		}
		mu.Lock()
		defer mu.Unlock()
		pending.mu.Lock()
		var row stamp
		for q, s := range pending.rows {
			if q.Run.RunID == report.RunID && q.Run.TargetID == report.TargetID {
				row = s
			}
		}
		pending.mu.Unlock()
		now := time.Now().UTC()
		if row != latest || row.Ticket == ([32]byte{}) || consumed[row.Query] || report.StartedAt != row.Query.Run.StartedAt || checkedTime(report.CompletedAt).After(now) || !now.Before(checkedTime(row.Query.Run.Deadline)) {
			deny()
			return
		}
		var proof endpointReply
		if peers["endpoint"].Call(r.Context(), "endpoint", row.Query, &proof) != nil || !matchesTerminalTrace(row, proof, report) {
			deny()
			return
		}
		f, e := os.CreateTemp(dir, ".pending-")
		if e != nil {
			deny()
			return
		}
		defer os.Remove(f.Name())
		n, e := f.Write(raw)
		closed := f.Close()
		if e != nil || n != len(raw) || closed != nil || os.Rename(f.Name(), filepath.Join(dir, "terminal.json")) != nil {
			deny()
			return
		}
		consumed[row.Query] = true
		row.Seen = time.Now().UTC()
		accepted = fileReply{row, sha256.Sum256(raw)}
		acceptedProof = proof
		w.WriteHeader(http.StatusNoContent)
	})
	// Do not advertise a receiver whose authenticated ingress failed to bind.
	if !c.Intake.IsValid() || c.Intake.Addr().IsUnspecified() || c.Intake.Port() == 0 {
		return nil, errObserver
	}
	listener, e := net.ListenTCP("tcp", net.TCPAddrFromAddrPort(c.Intake))
	if e != nil {
		return nil, errObserver
	}
	server := &http.Server{Handler: handle, ReadTimeout: 4 * time.Second, WriteTimeout: 4 * time.Second, MaxHeaderBytes: 4096}
	server.SetKeepAlivesEnabled(false)
	context.AfterFunc(ctx, func() { server.Close(); listener.Close() })
	stopped := make(chan struct{})
	go func() { defer close(stopped); _ = server.Serve(tls.NewListener(listener, cfg)) }()
	return func(ctx context.Context, op string, raw json.RawMessage) (any, error) {
		select {
		case <-stopped:
			return nil, errObserver
		default:
		}
		mu.Lock()
		defer mu.Unlock()
		switch op {
		case "enroll":
			s, ok := c.enrollment(raw)
			if !ok {
				return nil, errObserver
			}
			for k := range consumed {
				if !time.Now().Before(checkedTime(k.Run.Deadline)) {
					delete(consumed, k)
				}
			}
			if _, ok := pending.resolve(s.Query, &s); ok {
				if !s.Seen.After(latest.Seen) {
					return nil, errObserver
				}
				latest = s
				accepted = fileReply{}
				acceptedProof = endpointReply{}
				return s, nil
			}
		case "binding":
			var q lookup
			if !onlyJSON(raw, &q) || q != accepted.Stamp.Query {
				return nil, errObserver
			}
			if _, ok := pending.resolve(q, nil); ok {
				var proof endpointReply
				if peers["endpoint"].Call(ctx, "endpoint", q, &proof) != nil || proof != acceptedProof {
					accepted = fileReply{}
					return nil, errObserver
				}
				return accepted, nil
			}
		}
		return nil, errObserver
	}, nil
}

// A file may only bind to the independently observed HTTPS and UDP source
// addresses for the same ticket. The report cannot name the expected exit.
func matchesTerminalTrace(row stamp, proof endpointReply, report strictchecks.Report) bool {
	for _, s := range []stamp{proof.HTTPS, proof.STUN, proof.DNS} {
		if s.Query != row.Query || s.Ingress != row.Ingress || s.Ticket != row.Ticket || s.Seen.Before(row.Seen) || s.Seen.After(time.Now()) {
			return false
		}
	}
	if !proof.HTTPSExit.Is4() || proof.STUNExit != proof.HTTPSExit || !fieldLabel.MatchString(proof.DomainLabel) || proof.HTTPS.Seen.Before(proof.DNS.Seen) || proof.STUN.Seen.Before(proof.HTTPS.Seen) {
		return false
	}
	count := 0
	for _, o := range report.Observations {
		if o.ID != "terminal.egress.https_ipv4" && o.ID != "terminal.egress.udp_ipv4" {
			continue
		}
		var ip netip.Addr
		if o.Status != strictchecks.Observed || json.Unmarshal(o.Observed, &ip) != nil || ip != proof.HTTPSExit {
			return false
		}
		count++
	}
	return count == 2
}

func RunObserver(ctx context.Context, dir, role string, c ObserverConfig) error {
	var fn ObserverOperation
	var e error
	switch role {
	case "gateway":
		fn, e = gatewayObserver(ctx, c, dir)
	case "endpoint":
		fn, e = endpointObserver(c)
	case "intake":
		fn, e = intakeObserver(ctx, c, dir)
	case "controlled":
		return serveControlled(ctx, c)
	default:
		return errObserver
	}
	if e != nil {
		return e
	}
	return ServeObserver(ctx, dir, role, withObserverScope(role, c, fn))
}
