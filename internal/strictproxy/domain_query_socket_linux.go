//go:build linux

package strictproxy

import (
	"bytes"
	"context"
	"crypto/rand"
	"net"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"wayfinder/internal/strictprobe"
)

// An unnamed packet socket inherited by one managed child. No socket name,
// listening address or HTTP handoff, and no reuse across process replacement.
type domainQuerySocket struct {
	mu   sync.Mutex
	conn net.Conn
}

func newDomainQuerySocket() (*domainQuerySocket, *os.File, error) {
	pair, e := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if e != nil {
		return nil, nil, errDomainOwner
	}
	parent := os.NewFile(uintptr(pair[0]), "wayfinder-private-query")
	child := os.NewFile(uintptr(pair[1]), "wayfinder-private-query")
	defer parent.Close()
	conn, e := net.FileConn(parent)
	if e != nil {
		child.Close()
		return nil, nil, errDomainOwner
	}
	return &domainQuerySocket{conn: conn}, child, nil
}
func (s *domainQuerySocket) close() { _ = s.conn.Close() }

func (s *domainQuerySocket) exchange(ctx context.Context, wire []byte, valid func() bool) ([]byte, error) {
	if s == nil || !domainContext(ctx) || len(wire) < 12 || len(wire) > 512 || valid == nil || !s.mu.TryLock() {
		return nil, strictprobe.ErrRoundUnavailable
	}
	defer s.mu.Unlock()
	until, ok := ctx.Deadline()
	if !ok || !time.Now().Before(until) || s.conn.SetDeadline(until) != nil {
		return nil, strictprobe.ErrRoundUnavailable
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { _ = s.conn.SetDeadline(time.Now()); close(done) })
	defer func() {
		if !stop() {
			<-done
		}
	}()
	var token [16]byte
	if _, e := rand.Read(token[:]); e != nil {
		return nil, strictprobe.ErrRoundUnavailable
	}
	request := append(token[:], wire...)
	defer clear(request)
	if !valid() || ctx.Err() != nil {
		return nil, strictprobe.ErrRoundUnavailable
	}
	if n, e := s.conn.Write(request); e != nil || n != len(request) {
		return nil, strictprobe.ErrRoundUnavailable
	}
	reply := make([]byte, len(token)+maxDomainDNSMessage+1)
	// A canceled prior response can never become a current observation.
	for i := 0; i < 3; i++ {
		n, e := s.conn.Read(reply)
		if e != nil || n < len(token) || n == len(reply) || !valid() || ctx.Err() != nil {
			clear(reply)
			return nil, strictprobe.ErrRoundUnavailable
		}
		if bytes.Equal(reply[:len(token)], token[:]) {
			return reply[len(token):n], nil
		}
		clear(reply[:n])
	}
	return nil, strictprobe.ErrRoundUnavailable
}
