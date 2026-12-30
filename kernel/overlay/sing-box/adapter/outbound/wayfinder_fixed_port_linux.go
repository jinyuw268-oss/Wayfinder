//go:build linux

package outbound

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"net"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func init() {
	startWayfinderFixed = func(m *Manager) {
		if os.Getenv("WAYFINDER_FIXED_OWNER_V1") != "3" {
			return
		}
		typ, e := unix.GetsockoptInt(3, unix.SOL_SOCKET, unix.SO_TYPE)
		if e != nil || typ != unix.SOCK_SEQPACKET {
			return
		}
		m.access.RLock()
		record := m.fixedDiagnosticOwners["wf-fixed"]
		ok := len(m.outbounds) == 1 && record != nil && record.graph.generation == 1 && m.fixedDiagnosticReady && !m.fixedDiagnosticClosing
		m.access.RUnlock()
		if !ok {
			return
		}
		leaf, ok := record.leaf.(*fixedHTTPSLeaf)
		if !ok {
			return
		}
		a, e := m.fixedDiagnosticApproval("wf-fixed", 1, leaf.seal)
		if e != nil {
			return
		}
		f := os.NewFile(3, "wf-fixed")
		if f == nil {
			return
		}
		c, e := net.FileConn(f)
		f.Close()
		if e != nil {
			return
		}
		go m.serveWayfinderFixed(c, a, leaf)
	}
}

func (m *Manager) serveWayfinderFixed(c net.Conn, a fixedManagerApproval, l *fixedHTTPSLeaf) {
	defer c.Close()
	instance := sha256.Sum256(append([]byte("wf-fixed-instance-v1\x001\x00"+l.options.Instance+"\x00"), l.seal[:]...))
	hello := append(instance[:32:32], l.seal[:]...)
	if n, e := c.Write(hello); e != nil || n != len(hello) {
		return
	}
	var buf [34]byte
	for {
		if c.SetDeadline(time.Time{}) != nil {
			return
		}
		n, e := c.Read(buf[:])
		if e != nil || n != 33 || buf[0] != 'M' {
			return
		}
		nonce := [32]byte(buf[1:33])
		permit := fixedPermit(func(ctx context.Context) bool {
			end, ok := ctx.Deadline()
			if !ok || c.SetDeadline(end) != nil || ctx.Err() != nil {
				return false
			}
			buf[0] = 'R'
			if n, e := c.Write(buf[:33]); e != nil || n != 33 {
				return false
			}
			n, e := c.Read(buf[:])
			return e == nil && n == 33 && buf[0] == 'G' && bytes.Equal(nonce[:], buf[1:33]) && ctx.Err() == nil
		})
		ctx := context.WithValue(context.Background(), fixedPermitKey{}, permit)
		status, e := m.measureFixedDiagnostic(ctx, a)
		if e != nil {
			status = 0
		}
		binary.BigEndian.PutUint16(buf[:2], uint16(status))
		copy(buf[2:], nonce[:])
		if n, e := c.Write(buf[:]); e != nil || n != len(buf) {
			return
		}
	}
}
