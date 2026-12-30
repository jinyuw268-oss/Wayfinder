//go:build linux

package dns

import (
	"context"
	"net"
	"os"
	"sync"
	"time"

	mDNS "github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
	"golang.org/x/sys/unix"
)

// Only a managed child can receive the local socket pair. No listener,
// selected upstream, rule ID, key or expected answer crosses this descriptor.
type wayfinderDomainQuery struct {
	conn   net.Conn
	once   sync.Once
	cancel context.CancelFunc
}

func wayfinderInheritedDomainQuery() *wayfinderDomainQuery {
	const fd = 4
	typ, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE)
	if err != nil || typ != unix.SOCK_SEQPACKET {
		return nil
	}
	if addr, err := unix.Getpeername(fd); err != nil {
		return nil
	} else if _, ok := addr.(*unix.SockaddrUnix); !ok {
		return nil
	}
	unix.CloseOnExec(fd)
	f := os.NewFile(fd, "wayfinder-private-query")
	if f == nil {
		return nil
	}
	defer f.Close()
	conn, err := net.FileConn(f)
	if err != nil {
		return nil
	}
	return &wayfinderDomainQuery{conn: conn}
}

func (s *wayfinderDomainQuery) close() {
	if s == nil {
		return
	}
	if s.cancel != nil {
		s.cancel()
	}
	_ = s.conn.Close()
}

func (s *wayfinderDomainQuery) start(r *Router) {
	if s == nil || r == nil {
		return
	}
	s.once.Do(func() {
		ctx, cancel := context.WithCancel(r.ctx)
		s.cancel = cancel
		go func() { defer s.conn.Close(); defer cancel(); s.serve(ctx, r) }()
	})
}

// The same running DNS router handles the probe under the device-in rule
// scope. This observes DNS policy, never claims a terminal packet arrived.
func (s *wayfinderDomainQuery) serve(ctx context.Context, r *Router) {
	const token = 16
	var buf [token + 513]byte
	for ctx.Err() == nil {
		n, err := s.conn.Read(buf[:])
		if err != nil || n < token+12 || n >= len(buf) {
			return
		}
		var q mDNS.Msg
		if q.Unpack(buf[token:n]) != nil || q.Response || q.Opcode != mDNS.OpcodeQuery || q.Truncated || len(q.Question) != 1 || len(q.Answer)+len(q.Ns)+len(q.Extra) != 0 {
			return
		}
		question := q.Question[0]
		if question.Qclass != mDNS.ClassINET || (question.Qtype != mDNS.TypeA && question.Qtype != mDNS.TypeAAAA) {
			return
		}
		call, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		call, meta := adapter.ExtendContext(call)
		meta.Inbound = "device-in"
		reply, err := r.Exchange(call, &q, adapter.DNSQueryOptions{DisableCache: true})
		cancel()
		var packed []byte
		if err == nil && reply != nil {
			if raw, e := reply.Pack(); e == nil && len(raw) <= 65535 {
				packed = raw
			}
		}
		if ctx.Err() != nil {
			return
		}
		frame := append(buf[:token:token], packed...)
		if n, err = s.conn.Write(frame); err != nil || n != len(frame) {
			return
		}
	}
}
