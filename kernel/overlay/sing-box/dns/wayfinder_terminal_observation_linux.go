package dns

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
	"golang.org/x/sys/unix"
)

func init() {
	fd, e := strconv.Atoi(os.Getenv("WAYFINDER_TERMINAL_V1"))
	if e != nil || fd < 3 || fd > 5 {
		return
	}
	typ, e := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE)
	if e != nil || typ != unix.SOCK_SEQPACKET {
		return
	}
	if _, e = unix.Getpeername(fd); e != nil {
		return
	}
	unix.CloseOnExec(fd)
	wayfinderWriteObservation = func(ctx context.Context, q *dns.Msg, rule int) {
		meta := adapter.ContextFrom(ctx)
		if meta == nil || meta.Inbound != "device-in" || meta.InboundType != "tproxy" ||
			!meta.Source.Addr.Is4() || meta.Source.Port == 0 || q == nil || q.Response || len(q.Question) != 1 {
			return
		}
		question := q.Question[0]
		if question.Qclass != dns.ClassINET {
			return
		}
		var packet [46]byte
		ip := meta.Source.Addr.As4()
		copy(packet[:4], ip[:])
		binary.BigEndian.PutUint64(packet[4:12], uint64(time.Now().UnixNano()))
		binary.BigEndian.PutUint16(packet[12:14], uint16(rule+1))
		if rule < 0 {
			if question.Qtype != dns.TypeA && question.Qtype != dns.TypeAAAA {
				return
			}
			name := strings.ToLower(strings.TrimSuffix(question.Name, "."))
			if len(name) < 34 || name[32] != '.' || strings.Trim(name[:32], "abcdef0123456789") != "" {
				return
			}
			hash := sha256.Sum256([]byte(name))
			copy(packet[14:], hash[:])
		}
		// A slow or absent observer cannot block the DNS worker.
		_ = unix.Send(fd, packet[:], unix.MSG_DONTWAIT|unix.MSG_NOSIGNAL)
	}
}
