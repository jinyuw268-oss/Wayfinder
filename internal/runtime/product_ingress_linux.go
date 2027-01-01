package runtime

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"wayfinder/internal/remote"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/productipc"
)

type ingressKey struct{}

func productIngressListener(uid int) (*net.UnixListener, error) {
	return productPrivateListener(productipc.Session, uid)
}

func productPrivateListener(socket string, uid int) (*net.UnixListener, error) {
	if uid <= 0 || uid > 1<<30 {
		return nil, changeplan.ErrInvalid
	}
	var st unix.Stat_t
	// /var/run can itself be the OS link to /tmp/run on OpenWrt. The
	// package creates this child as root and only the child is writable
	// by the owner. Linux SO_PEERCRED is mandatory on both ends.
	if err := os.Mkdir(productipc.Directory, 0711); err == nil {
		if os.Chmod(productipc.Directory, 0711) != nil {
			return nil, changeplan.ErrStore
		}
	} else if !os.IsExist(err) {
		return nil, changeplan.ErrStore
	}
	if unix.Lstat(productipc.Directory, &st) != nil || st.Uid != 0 || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&0777 != 0711 {
		return nil, changeplan.ErrStore
	}
	ln, err := listenProductSocket(socket, uid)
	if err != nil {
		return nil, err
	}
	if os.Chmod(socket, 0600) != nil || os.Chown(socket, uid, -1) != nil {
		_ = ln.Close()
		return nil, changeplan.ErrStore
	}
	return ln, nil
}

// The caller already owns the exclusive trust lock. Preserve live sockets,
// links and foreign files. Only a dead socket from this owner may be removed.
func listenProductSocket(path string, uid int) (*net.UnixListener, error) {
	var st, again unix.Stat_t
	if unix.Lstat(path, &st) == nil {
		if st.Mode&unix.S_IFMT != unix.S_IFSOCK || int(st.Uid) != uid || st.Nlink != 1 {
			return nil, changeplan.ErrStore
		}
		c, e := net.DialTimeout("unix", path, 200*time.Millisecond)
		if e == nil {
			_ = c.Close()
			return nil, changeplan.ErrStore
		}
		if !errors.Is(e, unix.ECONNREFUSED) || unix.Lstat(path, &again) != nil ||
			st.Dev != again.Dev || st.Ino != again.Ino || unix.Unlink(path) != nil {
			return nil, changeplan.ErrStore
		}
	}
	return net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
}

func ingressContext(uid int) func(context.Context, net.Conn) context.Context {
	return func(ctx context.Context, conn net.Conn) context.Context {
		if uid > 0 && productipc.Peer(conn, uid) {
			return context.WithValue(ctx, ingressKey{}, true)
		}
		return ctx
	}
}

func authenticatedIngress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Value(ingressKey{}) != true || r.Host != "localhost" || r.URL.RequestURI() != remote.Path ||
			r.Method != http.MethodGet || len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Cookie")) != 0 ||
			r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			http.NotFound(w, r)
			return
		}
		// An authenticated Unix connection has no IP address. Keep the
		// transport guard in Server.ServeHTTP separate from Access proof.
		remote.ServeAuthenticatedLocalIngress(next, w, r)
	})
}
