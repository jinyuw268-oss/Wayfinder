//go:build linux

package strictfield

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

type endpointCommand struct {
	Action string
	Arm    *stamp
	Query  lookup
}

// The separate endpoint role reaches only one provisioned management
// address using mutual TLS. It cannot attest an event on its own.
func endpointObserver(c ObserverConfig) (ObserverOperation, error) {
	cfg, e := c.tls(false)
	if e != nil || !c.Control.IsValid() || !c.Control.Addr().Is4() || c.Control.Port() == 0 {
		return nil, errObserver
	}
	var pending enrollments
	tr := &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 4096}
	return func(ctx context.Context, op string, raw json.RawMessage) (any, error) {
		cmd := endpointCommand{Action: op}
		switch op {
		case "enroll":
			s, ok := c.enrollment(raw)
			if !ok {
				return nil, errObserver
			}
			if _, ok := pending.resolve(s.Query, &s); !ok {
				return nil, errObserver
			}
			cmd.Query = s.Query
			cmd.Arm = &s
		case "endpoint":
			if !onlyJSON(raw, &cmd.Query) {
				return nil, errObserver
			}
		default:
			return nil, errObserver
		}
		saved, ok := pending.resolve(cmd.Query, nil)
		if !ok {
			return nil, errObserver
		}
		data, e := json.Marshal(cmd)
		if e != nil {
			return nil, errObserver
		}
		req, e := http.NewRequestWithContext(ctx, "POST", "https://"+c.Control.String()+"/v1/evidence", bytes.NewReader(data))
		if e != nil {
			return nil, errObserver
		}
		resp, e := tr.RoundTrip(req)
		if e != nil {
			return nil, errObserver
		}
		defer resp.Body.Close()
		body, e := io.ReadAll(io.LimitReader(resp.Body, 8193))
		if e != nil || len(body) > 8192 || resp.StatusCode != 200 {
			return nil, errObserver
		}
		if op == "enroll" {
			var reply stamp
			if !onlyJSON(body, &reply) || reply != saved {
				return nil, errObserver
			}
			return reply, nil
		}
		var proof endpointReply
		if !onlyJSON(body, &proof) || !fieldLabel.MatchString(proof.DomainLabel) {
			return nil, errObserver
		}
		for _, s := range []stamp{proof.HTTPS, proof.STUN, proof.DNS} {
			if s.Ticket != saved.Ticket || s.Query != saved.Query || s.Ingress != saved.Ingress || s.Seen.Before(saved.Seen) || s.Seen.After(time.Now()) {
				return nil, errObserver
			}
		}
		return proof, nil
	}, nil
}

type controlledFlow struct {
	issued      stamp
	answer      endpointReply
	transaction string
	ambiguous   bool
}
type controlledEndpoint struct {
	c      ObserverConfig
	arms   enrollments
	mu     sync.Mutex
	flows  map[string]*controlledFlow
	labels map[string]time.Time
}

func (s *controlledEndpoint) expire(now time.Time) {
	for key, f := range s.flows {
		if !now.Before(checkedTime(f.issued.Query.Run.Deadline)) {
			delete(s.flows, key)
		}
	}
	for label, at := range s.labels {
		if now.Sub(at) > 2*time.Minute {
			delete(s.labels, label)
		}
	}
}
func (s *controlledEndpoint) control(w http.ResponseWriter, r *http.Request) {
	deny := func() { http.Error(w, "unavailable", 403) }
	if r.Method != "POST" || r.URL.RequestURI() != "/v1/evidence" || r.TLS == nil {
		deny()
		return
	}
	var q endpointCommand
	data, e := io.ReadAll(io.LimitReader(r.Body, 8193))
	if e != nil || len(data) > 8192 || !onlyJSON(data, &q) || q.Query.Target != s.c.Target {
		deny()
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire(time.Now())
	id := q.Query.Run.RunID
	w.Header().Set("Cache-Control", "no-store")
	switch q.Action {
	case "enroll":
		if q.Arm == nil || q.Query != q.Arm.Query || s.flows[id] != nil {
			deny()
			return
		}
		row, ok := s.arms.resolve(q.Query, q.Arm)
		if !ok {
			deny()
			return
		}
		s.flows[id] = &controlledFlow{issued: row}
		_ = json.NewEncoder(w).Encode(row)
	case "endpoint":
		f := s.flows[id]
		if f == nil || f.issued.Query != q.Query || q.Arm != nil || f.ambiguous || f.answer.STUN.Seen.IsZero() {
			deny()
			return
		}
		_ = json.NewEncoder(w).Encode(f.answer)
	default:
		deny()
	}
}
func (s *controlledEndpoint) echo(w http.ResponseWriter, r *http.Request) {
	peer, e := netip.ParseAddrPort(r.RemoteAddr)
	if e != nil || r.Method != "GET" || r.URL.RequestURI() != "/wayfinder/v1/exit-ip" || !slices.Contains(s.c.AllowedExits, peer.Addr().Unmap()) {
		http.Error(w, "unavailable", 403)
		return
	}
	ip := peer.Addr().Unmap()
	id, label, txn := r.Header.Get("X-Wayfinder-Round"), r.Header.Get("X-Wayfinder-Label"), r.Header.Get("X-Wayfinder-Transaction")
	if roundID.MatchString(id) && fieldLabel.MatchString(label) && len(txn) == 24 {
		s.mu.Lock()
		now := time.Now().UTC()
		s.expire(now)
		f := s.flows[id]
		at, found := s.labels[label]
		_, err := hex.DecodeString(txn)
		if f != nil && err == nil {
			if f.transaction != "" {
				f.ambiguous = true
			}
			for _, old := range s.flows {
				if old.transaction == txn || old.answer.DomainLabel == label {
					old.ambiguous = true
					f.ambiguous = true
				}
			}
			if found && !at.Before(f.issued.Seen) && !at.After(now) && !f.ambiguous {
				f.answer.DNS = f.issued
				f.answer.DNS.Seen = at
				f.answer.HTTPS = f.issued
				f.answer.HTTPS.Seen = now
				f.answer.HTTPSExit = ip
				f.answer.DomainLabel = label
				f.transaction = txn
			}
		}
		s.mu.Unlock()
	}
	w.Header().Set("Content-Type", "text/plain")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, ip.String())
}
func (s *controlledEndpoint) binding(packet []byte, peer netip.AddrPort) []byte {
	if !slices.Contains(s.c.AllowedExits, peer.Addr()) || !peer.Addr().Is4() || len(packet) != 20 || !bytes.Equal(packet[:8], []byte{0, 1, 0, 0, 33, 18, 164, 66}) {
		return nil
	}
	transaction := hex.EncodeToString(packet[8:])
	s.mu.Lock()
	now := time.Now().UTC()
	s.expire(now)
	for _, f := range s.flows {
		if f.transaction != transaction {
			continue
		}
		if f.answer.HTTPSExit != peer.Addr() || !f.answer.STUN.Seen.IsZero() {
			f.ambiguous = true
			continue
		}
		f.answer.STUN = f.issued
		f.answer.STUN.Seen = now
		f.answer.STUNExit = peer.Addr()
	}
	s.mu.Unlock()
	reply := make([]byte, 32)
	reply[0], reply[1], reply[3] = 1, 1, 12
	copy(reply[4:20], packet[4:])
	reply[21], reply[23], reply[25] = 32, 8, 1
	binary.BigEndian.PutUint16(reply[26:28], peer.Port()^0x2112)
	ip := peer.Addr().As4()
	for i, b := range ip {
		reply[28+i] = b ^ packet[4+i]
	}
	return reply
}
func (s *controlledEndpoint) dns(packet []byte, _ netip.AddrPort) []byte {
	var req dnsmessage.Message
	if len(packet) > 512 || req.Unpack(packet) != nil || req.Response || req.OpCode != 0 || len(req.Questions) != 1 || len(req.Answers) != 0 || len(req.Authorities) != 0 {
		return nil
	}
	q := req.Questions[0]
	if q.Class != dnsmessage.ClassINET || (q.Type != dnsmessage.TypeA && q.Type != dnsmessage.TypeAAAA) {
		return nil
	}
	name := strings.ToLower(q.Name.String())
	suffix := "." + s.c.Zone + "."
	label := strings.TrimSuffix(name, suffix)
	apex := name == s.c.Zone+"."
	if !apex && (!strings.HasSuffix(name, suffix) || (len(label) != 24 && len(label) != 32)) {
		return nil
	}
	if _, e := hex.DecodeString(label); !apex && e != nil {
		return nil
	}
	response := dnsmessage.Message{Header: dnsmessage.Header{ID: req.ID, Response: true, Authoritative: true, RecursionDesired: req.RecursionDesired}, Questions: []dnsmessage.Question{q}}
	if q.Type == dnsmessage.TypeA {
		response.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Type: q.Type, Class: q.Class, TTL: 0}, Body: &dnsmessage.AResource{A: s.c.Answer.As4()}}}
		if !apex && len(label) == 32 {
			s.mu.Lock()
			now := time.Now().UTC()
			s.expire(now)
			if _, ok := s.labels[label]; !ok && len(s.labels) < 2048 {
				s.labels[label] = now
			}
			s.mu.Unlock()
		}
	}
	out, e := response.Pack()
	if e != nil {
		return nil
	}
	return out
}

type datagram func([]byte, netip.AddrPort) []byte

func serveUDP(ctx context.Context, addr netip.AddrPort, handler datagram) error {
	c, e := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(addr))
	if e != nil {
		return errObserver
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	var buf [1025]byte
	for {
		n, peer, e := c.ReadFromUDPAddrPort(buf[:])
		if e != nil {
			return errObserver
		}
		if reply := handler(buf[:n], peer); len(reply) > 0 {
			_, _ = c.WriteToUDPAddrPort(reply, peer)
		}
	}
}
func (s *controlledEndpoint) dnsTCP(ctx context.Context) error {
	l, e := net.ListenTCP("tcp4", net.TCPAddrFromAddrPort(s.c.DNS))
	if e != nil {
		return errObserver
	}
	defer l.Close()
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	slots := make(chan struct{}, 32)
	for {
		c, e := l.AcceptTCP()
		if e != nil {
			return errObserver
		}
		select {
		case slots <- struct{}{}:
		default:
			c.Close()
			continue
		}
		go func() {
			defer func() { <-slots }()
			defer c.Close()
			if c.SetDeadline(time.Now().Add(2*time.Second)) != nil {
				return
			}
			var buf [514]byte
			if _, e := io.ReadFull(c, buf[:2]); e != nil {
				return
			}
			n := int(binary.BigEndian.Uint16(buf[:2]))
			if n > 512 {
				return
			}
			if _, e := io.ReadFull(c, buf[:n]); e != nil {
				return
			}
			reply := s.dns(buf[:n], netip.AddrPort{})
			if len(reply) > 0 {
				_, _ = c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(reply))), reply...))
			}
		}()
	}
}

func serveControlled(ctx context.Context, c ObserverConfig) error {
	for _, v := range []netip.AddrPort{c.HTTPS, c.Control, c.DNS, c.STUN} {
		if !v.Addr().Is4() || v.Addr().IsUnspecified() || v.Port() == 0 {
			return errObserver
		}
	}
	if c.Target == "" || c.Zone == "" || !c.Answer.Is4() || c.Answer.IsPrivate() || !c.Answer.IsGlobalUnicast() || len(c.AllowedExits) == 0 {
		return errObserver
	}
	for _, ip := range c.AllowedExits {
		if !ip.Is4() || ip.IsPrivate() || !ip.IsGlobalUnicast() {
			return errObserver
		}
	}
	cfg, e := c.tls(true)
	if e != nil {
		return e
	}
	public := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: cfg.Certificates, NextProtos: []string{"http/1.1"}}
	s := &controlledEndpoint{c: c, flows: make(map[string]*controlledFlow), labels: make(map[string]time.Time)}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 5)
	go func() { done <- privateHTTP(ctx, c.Control, cfg, http.HandlerFunc(s.control)) }()
	go func() { done <- privateHTTP(ctx, c.HTTPS, public, http.HandlerFunc(s.echo)) }()
	go func() { done <- serveUDP(ctx, c.STUN, s.binding) }()
	go func() { done <- serveUDP(ctx, c.DNS, s.dns) }()
	go func() { done <- s.dnsTCP(ctx) }()
	return <-done
}
