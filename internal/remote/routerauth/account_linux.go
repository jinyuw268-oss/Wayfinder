// Package routerauth adapts the existing OpenWrt system administrator to
// local enrollment. It never edits a system account or accepts a remote name.
package routerauth

import (
	"bytes"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"wayfinder/internal/remote/localsetup"
)

var unavailable = errors.New("local administrator unavailable")

// Only the stock OpenWrt system administrator is supported. Custom rpcd
// backends and other accounts need their own trust decisions.
func credential(passwd, shadow, rpcd []byte, now time.Time) ([]byte, error) {
	if !rpcdAdmin(string(rpcd)) {
		return nil, unavailable
	}
	root := false
	for _, line := range strings.Split(string(passwd), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, ":")
		if len(f) != 7 {
			return nil, unavailable
		}
		if f[0] != "root" {
			if f[2] == "0" {
				return nil, unavailable
			}
			continue
		}
		if root || f[1] != "x" || f[2] != "0" || f[3] != "0" || !slices.Contains([]string{"/bin/ash", "/bin/sh", "/bin/bash"}, f[6]) {
			return nil, unavailable
		}
		root = true
	}
	if !root {
		return nil, unavailable
	}
	var selected []byte
	for line := range bytes.SplitSeq(shadow, []byte("\n")) {
		if !bytes.HasPrefix(line, []byte("root:")) {
			continue
		}
		f := bytes.Split(line, []byte(":"))
		if len(f) != 9 || selected != nil || !validAge(f, now) {
			return nil, unavailable
		}
		if _, err := localsetup.PrefixOf(f[1]); err != nil {
			return nil, unavailable
		}
		selected = f[1]
	}
	if selected == nil {
		return nil, unavailable
	}
	return bytes.Clone(selected), nil
}

func validAge(f [][]byte, now time.Time) bool {
	// BusyBox leaves the change field empty on an uninitialized account.
	// Never treat a forced change, an expired password or a disabled login as active.
	days := now.Unix() / 86400
	if days < 18262 || len(f[8]) != 0 {
		return false
	}
	var value [8]int64
	for i := 2; i <= 7; i++ {
		if len(f[i]) == 0 {
			value[i] = -1
			continue
		}
		n, err := strconv.ParseUint(string(f[i]), 10, 31)
		if err != nil {
			return false
		}
		value[i] = int64(n)
	}
	return value[2] != 0 && value[2] <= days && (value[7] < 0 || days < value[7]) &&
		(value[4] < 0 || value[2] < 0 || value[2]+value[4] > days)
}

// Accept the stock UCI syntax and fail closed on ambiguity, duplicate
// administrator sections, or additional access restrictions. No shell eval.
func rpcdAdmin(raw string) bool {
	var login, found bool
	opts := map[string]string{}
	finish := func() bool {
		if !login || opts["username"] != "root" {
			return true
		}
		if found || len(opts) != 4 || opts["password"] != "$p$root" || opts["read"] != "*" || opts["write"] != "*" {
			return false
		}
		found = true
		return true
	}
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		words := strings.Fields(line)
		for i, v := range words {
			if strings.HasPrefix(v, "#") {
				words = words[:i]
				break
			}
			if len(v) >= 2 && (v[0] == '\'' || v[0] == '"') && v[len(v)-1] == v[0] {
				v = v[1 : len(v)-1]
			}
			if strings.ContainsAny(v, "'\"\\\x00") {
				return false
			}
			words[i] = v
		}
		if len(words) < 2 || len(words) > 3 {
			return false
		}
		if words[0] == "config" {
			if !finish() {
				return false
			}
			opts = map[string]string{}
			login = words[1] == "login"
			continue
		}
		if len(words) != 3 || (words[0] != "option" && words[0] != "list") {
			return false
		}
		if !login {
			continue
		}
		key := words[1]
		if _, ok := opts[key]; ok {
			return false
		}
		if (key == "read" || key == "write") != (words[0] == "list") {
			return false
		}
		opts[key] = words[2]
	}
	return finish() && found
}

func systemFile(name string, uid uint32, modes ...uint32) ([]byte, error) {
	fd, err := unix.Open(name, unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, unavailable
	}
	defer unix.Close(fd)
	var st, after unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != uid || st.Nlink != 1 ||
		!slices.Contains(modes, st.Mode&07777) || st.Size < 1 || st.Size > 128<<10 || st.Mode&0777 == 0640 && st.Gid != 0 {
		return nil, unavailable
	}
	b := make([]byte, int(st.Size))
	for offset := 0; offset < len(b); {
		n, e := unix.Read(fd, b[offset:])
		if e != nil || n <= 0 {
			clear(b)
			return nil, io.ErrUnexpectedEOF
		}
		offset += n
	}
	if unix.Lstat(name, &after) != nil || after.Ino != st.Ino || after.Dev != st.Dev || st.Ctim != after.Ctim || after.Size != st.Size {
		clear(b)
		return nil, unavailable
	}
	return b, nil
}

func systemCredential() ([]byte, error) {
	if os.Geteuid() != 0 {
		return nil, unavailable
	}
	passwd, e := systemFile("/etc/passwd", 0, 0644, 0600)
	if e != nil {
		return nil, e
	}
	auth, e := systemFile("/etc/config/rpcd", 0, 0644, 0600, 0400)
	if e != nil {
		return nil, e
	}
	shadow, e := systemFile("/etc/shadow", 0, 0600, 0400, 0640)
	if e != nil {
		return nil, e
	}
	defer clear(shadow)
	return credential(passwd, shadow, auth, time.Now())
}
