//go:build linux

package strictproxy

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"reflect"
	"strconv"

	"crypto/rand"
	"encoding/hex"
	"errors"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	singJSON "github.com/sagernet/sing/common/json"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
)

type domainReadbackRule struct {
	Inbound     []string `json:"inbound"`
	Domain      []string `json:"domain,omitempty"`
	DomainRegex []string `json:"domain_regex,omitempty"`
	Action      string   `json:"action"`
	Server      string   `json:"server,omitempty"`
}

// Limit the readback protocol to the exact single-domain grammar used by the
// managed builder. Pinned diagnostic String methods truncate longer lists;
// rejecting everything outside this grammar is part of the digest contract.
// The parent does not import the full runtime rule engine (the panel
// intentionally locks a narrower module graph). Independently encode the
// exact restricted grammar of the pinned compiled String/action format.
// The child independently builds, starts and hashes actual selected compiled
// objects. Neither the parent expectation nor plan generation is sent to it.
func domainExpectedDigest(ctx context.Context, opts []option.DNSRule) ([32]byte, bool) {
	var empty [32]byte
	if len(opts) == 0 || len(opts) > 256 {
		return empty, false
	}
	h := sha256.New()
	h.Write([]byte("wayfinder-compiled-dns-v1\x00"))
	for _, o := range opts {
		if o.Type != C.RuleTypeDefault {
			return empty, false
		}
		d := o.DefaultOptions
		if len(d.Inbound) != 1 || d.Inbound[0] != "device-in" || len(d.Domain)+len(d.DomainRegex) != 1 ||
			!(d.Action == "reject" || d.Action == "route" && len(d.Domain) == 1 && d.RouteOptions.Server == "wfs-dns") {
			return empty, false
		}
		canonical := domainReadbackRule{Inbound: d.Inbound, Domain: d.Domain, DomainRegex: d.DomainRegex, Action: d.Action, Server: d.RouteOptions.Server}
		raw, e := json.Marshal(canonical)
		if e != nil {
			return empty, false
		}
		parsed, e := singJSON.UnmarshalExtendedContext[option.DNSRule](ctx, raw)
		if e != nil || !reflect.DeepEqual(parsed, o) {
			return empty, false
		}
		item := "inbound=device-in "
		if len(d.Domain) == 1 {
			if d.Domain[0] == "" {
				return empty, false
			}
			item += "domain=" + d.Domain[0]
		} else {
			if d.DomainRegex[0] == "" {
				return empty, false
			}
			item += "domain_regex=" + d.DomainRegex[0]
		}
		action := d.Action
		if action == "route" {
			action = "route(wfs-dns)"
		}
		for _, piece := range []string{item, d.Action, action} {
			binary.Write(h, binary.BigEndian, uint32(len(piece)))
			h.Write([]byte(piece))
		}
	}
	copy(empty[:], h.Sum(nil))
	return empty, true
}

const domainFrameSize = 45

type linuxDomainChannel struct {
	queries     *domainQuerySocket
	mu          sync.Mutex
	file        *os.File
	fd          int
	lifetime    <-chan struct{}
	expectation domainLaunchExpectation
	expectedMAC [32]byte
	pending     []byte
	phase       byte
	dead        bool
}

func expectedCompiledDomainDigest(ctx context.Context, raw []byte) ([32]byte, bool) {
	var input struct {
		DNS struct{ Rules []json.RawMessage }
	}
	var empty [32]byte
	if json.Unmarshal(raw, &input) != nil || len(input.DNS.Rules) == 0 || len(input.DNS.Rules) > 256 {
		return empty, false
	}
	var opts []option.DNSRule
	for _, b := range input.DNS.Rules {
		v, e := singJSON.UnmarshalExtendedContext[option.DNSRule](ctx, b)
		if e != nil {
			return empty, false
		}
		opts = append(opts, v)
	}
	digest, ok := domainExpectedDigest(ctx, opts)
	return digest, ok
}

func newLinuxDomainChannel(ctx context.Context, raw []byte, expectation domainLaunchExpectation, lifetime <-chan struct{}) (*linuxDomainChannel, *os.File, string, error) {
	if !validDomainKey(expectation.key) || expectation.generation == 0 || expectation.version == "" {
		return nil, nil, "", errDomainOwner
	}
	digest, ok := expectedCompiledDomainDigest(ctx, raw)
	if !ok {
		return nil, nil, "", errDomainOwner
	}
	var salt [32]byte
	if _, e := rand.Read(salt[:]); e != nil {
		return nil, nil, "", errDomainOwner
	}
	read, write, e := os.Pipe()
	if e != nil {
		return nil, nil, "", errDomainOwner
	}
	fd := int(read.Fd())
	if e = syscall.SetNonblock(fd, true); e != nil {
		read.Close()
		write.Close()
		return nil, nil, "", errDomainOwner
	}
	r := &linuxDomainChannel{file: read, fd: fd, lifetime: lifetime, expectation: expectation}
	mac := hmac.New(sha256.New, salt[:])
	mac.Write(digest[:])
	copy(r.expectedMAC[:], mac.Sum(nil))
	return r, write, hex.EncodeToString(salt[:]), nil
}
func (r *linuxDomainChannel) revokeLocked() {
	if !r.dead {
		r.dead = true
		if r.queries != nil {
			r.queries.close()
		}
		r.phase = 0
		r.pending = nil
		_ = r.file.Close()
	}
}
func (r *linuxDomainChannel) close() { r.mu.Lock(); defer r.mu.Unlock(); r.revokeLocked() }

func (r *linuxDomainChannel) consume(b []byte) bool {
	if string(b[:4]) != "WFD1" || binary.BigEndian.Uint64(b[5:13]) != 1 {
		return false
	}
	switch b[4] {
	case 0:
		var zero [32]byte
		if r.phase != 0 || !hmac.Equal(b[13:], zero[:]) {
			return false
		}
		r.phase = 1
	case 1:
		if r.phase != 1 || !hmac.Equal(b[13:], r.expectedMAC[:]) {
			return false
		}
		r.phase = 2
	case 2:
		if r.phase != 2 || !hmac.Equal(b[13:], r.expectedMAC[:]) {
			return false
		}
		r.phase = 3
	default:
		return false
	}
	return true
}
func (r *linuxDomainChannel) readAppliedDomain(ctx context.Context) (linuxAppliedDomainSample, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var absent linuxAppliedDomainSample
	if !domainContext(ctx) || r.dead {
		return absent, errDomainOwner
	}
	select {
	case <-r.lifetime:
		r.revokeLocked()
		return absent, errDomainOwner
	default:
	}
	// Drain the exact retained descriptor on every read. No goroutine cache,
	// HTTP server, write path or retry by process identifier. Future epochs
	// cannot be mapped to the old approved local generation even if the
	// compiled content digest is identical.
	for reads := 0; reads < 8; reads++ {
		var buf [domainFrameSize * 4]byte
		n, e := syscall.Read(r.fd, buf[:])
		if errors.Is(e, syscall.EAGAIN) || errors.Is(e, syscall.EWOULDBLOCK) {
			if len(r.pending) != 0 || r.phase != 3 || !domainContext(ctx) {
				return absent, errDomainOwner
			}
			w := r.expectation
			return linuxAppliedDomainSample{lifetime: r.lifetime, observed: domainInstallWitness{key: w.key, generation: w.generation, version: w.version, installed: true, healthy: true}}, nil
		}
		if n <= 0 || e != nil {
			r.revokeLocked()
			return absent, errDomainOwner
		}
		r.pending = append(r.pending, buf[:n]...)
		for len(r.pending) >= domainFrameSize {
			if !r.consume(r.pending[:domainFrameSize]) {
				r.revokeLocked()
				return absent, errDomainOwner
			}
			r.pending = r.pending[domainFrameSize:]
		}
	}
	r.revokeLocked()
	return absent, errDomainOwner
}

// linuxDomainProcessRun records the result of the already-held child. waitErr
// is read only after done closes, which also publishes read-side shutdown.
type linuxDomainProcessRun struct {
	done    <-chan struct{}
	waitErr error
}

// startLinuxDomainProcess is shared by the original sealed launch and private
// offline lifecycle tests. It does not select a command, alter namespaces,
// build configuration, create an endpoint or register authority.
func startLinuxDomainProcess(ctx context.Context, x *linuxInstance, proc *exec.Cmd, raw []byte, install *domainLaunchExpectation, pair bool) (*linuxDomainProcessRun, error) {
	if x == nil || proc == nil || proc.Process != nil || len(proc.ExtraFiles) != 0 ||
		x.done != nil || x.appliedDomain != nil || (x.proc != nil && x.proc != proc) {
		return nil, errDomainOwner
	}
	done := make(chan struct{})
	run := &linuxDomainProcessRun{done: done}
	var report *linuxDomainChannel
	proc.Env = cleanObservationEnvironment()
	if install != nil && !pair {
		var writer *os.File
		var salt string
		var e error
		report, writer, salt, e = newLinuxDomainChannel(ctx, raw, *install, done)
		if e != nil {
			return nil, errDomainOwner
		}
		defer writer.Close()
		// The dedicated readback descriptor is inherited as FD 3. The parent
		// holds only the read end after Start; no address-based reacquisition.
		proc.ExtraFiles = []*os.File{writer}
		proc.Env = append(proc.Env, "WAYFINDER_DOMAIN_REPORT_V1="+salt)
		if observer := domainQueryOwner(ctx, install.key); observer != nil {
			side, child, err := newDomainQuerySocket()
			if err != nil {
				report.close()
				return nil, errDomainOwner
			}
			defer child.Close()
			report.queries = side
			proc.ExtraFiles = append(proc.ExtraFiles, child)
			proc.Env = append(proc.Env, "WAYFINDER_DOMAIN_QUERY_V1=4")
		}
	}
	var observer *terminalObserver
	if (install != nil || x.fixed != nil || pair) && x.device.IP != "" {
		side, child, e := newDomainQuerySocket()
		if e != nil {
			if report != nil {
				report.close()
			}
			return nil, e
		}
		defer child.Close()
		observer = &terminalObserver{side: side}
		proc.Env = append(proc.Env, "WAYFINDER_TERMINAL_V1="+strconv.Itoa(3+len(proc.ExtraFiles)))
		proc.ExtraFiles = append(proc.ExtraFiles, child)
	}
	if e := proc.Start(); e != nil {
		if observer != nil {
			observer.side.close()
		}
		if report != nil {
			report.close()
		}
		return nil, e
	}
	x.terminalDNS = observer
	if observer != nil {
		go observer.listen(x.device.IP)
	}
	x.proc = proc
	x.done = done
	if report != nil {
		x.appliedDomain = report
	}
	go func() {
		defer close(done)
		run.waitErr = proc.Wait()
		if observer != nil {
			observer.side.close()
		}
		if report != nil {
			report.close()
		}
	}()
	return run, nil
}

func cleanObservationEnvironment() []string {
	return slices.DeleteFunc(os.Environ(), func(v string) bool {
		return strings.HasPrefix(v, "WAYFINDER_TERMINAL_V1=") || strings.HasPrefix(v, "WAYFINDER_DOMAIN_REPORT_V1=") || strings.HasPrefix(v, "WAYFINDER_DOMAIN_QUERY_V1=")
	})
}

// The nsenter process already owns descriptor 3. Give only its freshly
// started child the new observation endpoint, never reuse the old reader.
func startObservedPairReplacement(x *linuxInstance, proc *exec.Cmd) error {
	if x == nil || x.Alive() || x.device.IP == "" || proc == nil || proc.Process != nil || len(proc.ExtraFiles) != 1 {
		return errPair
	}
	side, child, e := newDomainQuerySocket()
	if e != nil {
		return errPair
	}
	defer child.Close()
	proc.Env = append(cleanObservationEnvironment(), "WAYFINDER_TERMINAL_V1=4")
	proc.ExtraFiles = append(proc.ExtraFiles, child)
	if e := proc.Start(); e != nil {
		side.close()
		return e
	}
	o := &terminalObserver{side: side}
	done := make(chan struct{})
	x.proc, x.done, x.terminalDNS = proc, done, o
	go o.listen(x.device.IP)
	go func() { _ = proc.Wait(); side.close(); close(done) }()
	return nil
}
