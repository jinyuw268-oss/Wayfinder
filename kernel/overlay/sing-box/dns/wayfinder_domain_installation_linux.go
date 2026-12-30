//go:build linux

package dns

import (
	"encoding/hex"
	"golang.org/x/sys/unix"
	"os"
	"syscall"
)

func init() { wayfinderOpenDomainReport = wayfinderOpenInheritedDomainReport }

func wayfinderOpenInheritedDomainReport() *wayfinderDomainReporter {
	// Only the optional managed launch receives this descriptor and salt.
	// The writer is anonymous, never opened by path or rediscovered by PID.
	marker := os.Getenv("WAYFINDER_DOMAIN_REPORT_V1")
	if len(marker) != 64 {
		return nil
	}
	salt, e := hex.DecodeString(marker)
	if e != nil {
		return nil
	}
	_ = os.Unsetenv("WAYFINDER_DOMAIN_REPORT_V1")
	const fd = 3
	var st syscall.Stat_t
	if syscall.Fstat(fd, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFIFO {
		return nil
	}
	flags, e := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	if e != nil || flags&unix.O_ACCMODE != unix.O_WRONLY {
		return nil
	}
	syscall.CloseOnExec(fd)
	if syscall.SetNonblock(fd, true) != nil {
		return nil
	}
	f := os.NewFile(fd, "wayfinder-domain-report")
	if f == nil {
		return nil
	}
	r := &wayfinderDomainReporter{stream: wayfinderPipeWriter{f, fd}}
	if os.Getenv("WAYFINDER_DOMAIN_QUERY_V1") == "4" {
		_ = os.Unsetenv("WAYFINDER_DOMAIN_QUERY_V1")
		r.observer = wayfinderInheritedDomainQuery()
	}
	copy(r.salt[:], salt)
	return r
}

type wayfinderPipeWriter struct {
	f  *os.File
	fd int
}

func (w wayfinderPipeWriter) Write(b []byte) (int, error) { return syscall.Write(w.fd, b) }
func (w wayfinderPipeWriter) Close() error                { return w.f.Close() }
