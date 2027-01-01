//go:build linux

// Package directnet binds the two outbound management processes to distinct
// non-login accounts. It never grants an exception to the main panel.
package directnet

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	home      = "/etc/wayfinder-remote-product"
	OwnerFile = home + "/owner.json"
	install   = "/usr/libexec/wayfinder-remote-owner"
)

var unavailable = errors.New("independent management network unavailable")
var issuerPattern = regexp.MustCompile(`^https://[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.cloudflareaccess\.com$`)
var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var routerPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type account struct{ uid, gid uint32 }
type accounts struct{ ingress, connector, access account }

type Network struct {
	users  accounts
	host   string
	dns    netip.Addr
	binary string
	phone  bool
}

func numeric(s string) (uint32, bool) {
	n, e := strconv.ParseUint(s, 10, 32)
	return uint32(n), e == nil && strconv.FormatUint(n, 10) == s
}

func serviceAccounts(passwd, group []byte) (accounts, error) {
	return serviceUsers(passwd, group, nil)
}

func serviceUsers(passwd, group []byte, setup *account) (accounts, error) {
	var out accounts
	wanted := map[string]*account{"wfremote": &out.ingress, "wfconnect": &out.connector, "wfaccess": &out.access}
	if setup != nil {
		wanted["wfsetup"] = setup
	}
	uids, gids, groups := map[uint32]int{}, map[uint32]int{}, map[uint32]int{}
	for _, line := range strings.Split(string(passwd), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, ":")
		if len(f) != 7 {
			return accounts{}, unavailable
		}
		uid, ok := numeric(f[2])
		gid, valid := numeric(f[3])
		if !ok || !valid {
			return accounts{}, unavailable
		}
		uids[uid]++
		gids[gid]++
		if a := wanted[f[0]]; a != nil {
			if a.uid != 0 || f[1] != "x" || uid == 0 || gid == 0 || uid == 65534 || gid == 65534 || uid > 1<<30 || gid > 1<<30 ||
				f[5] != "/nonexistent" || f[6] != "/bin/false" {
				return accounts{}, unavailable
			}
			*a = account{uid, gid}
		}
	}
	names := map[string]bool{}
	for _, line := range strings.Split(string(group), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, ":")
		if len(f) != 4 {
			return accounts{}, unavailable
		}
		gid, ok := numeric(f[2])
		if !ok {
			return accounts{}, unavailable
		}
		groups[gid]++
		if a := wanted[f[0]]; a != nil {
			if names[f[0]] || a.gid != gid || f[3] != "" && f[3] != f[0] {
				return accounts{}, unavailable
			}
			names[f[0]] = true
		}
		for _, member := range strings.Split(f[3], ",") {
			if a := wanted[member]; a != nil && member != f[0] {
				return accounts{}, unavailable
			}
		}
	}
	for name, a := range wanted {
		if a.uid == 0 || a.gid == 0 || !names[name] || uids[a.uid] != 1 || gids[a.gid] != 1 || groups[a.gid] != 1 {
			return accounts{}, unavailable
		}
	}
	return out, nil
}

// The installed account pins and configuration are readable only through
// trusted parents. Do not follow links or accept partially rewritten files.
func secureFile(path string, modes ...uint32) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, unavailable
	}
	dir, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, unavailable
	}
	defer func() { _ = unix.Close(dir) }()
	for _, part := range strings.Split(strings.TrimPrefix(filepath.Dir(path), "/"), "/") {
		next, e := unix.Openat(dir, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if e != nil {
			return nil, unavailable
		}
		_ = unix.Close(dir)
		dir = next
		var st unix.Stat_t
		if unix.Fstat(dir, &st) != nil || st.Uid != 0 || st.Mode&0022 != 0 || part == "wayfinder-remote-product" && st.Mode&07777 != 0700 {
			return nil, unavailable
		}
	}
	fd, err := unix.Openat(dir, filepath.Base(path), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, unavailable
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != 0 || st.Nlink != 1 || st.Mode&unix.S_IFMT != unix.S_IFREG || !slices.Contains(modes, st.Mode&07777) {
		_ = unix.Close(fd)
		return nil, unavailable
	}
	return os.NewFile(uintptr(fd), filepath.Base(path)), nil
}

func read(path string, modes ...uint32) ([]byte, error) {
	f, err := secureFile(path, modes...)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var before, after unix.Stat_t
	if unix.Fstat(int(f.Fd()), &before) != nil || before.Size < 1 || before.Size > 64<<10 {
		return nil, unavailable
	}
	b, err := io.ReadAll(io.LimitReader(f, before.Size+1))
	if err != nil || int64(len(b)) != before.Size || unix.Fstat(int(f.Fd()), &after) != nil || before.Ctim != after.Ctim || before.Mtim != after.Mtim {
		clear(b)
		return nil, unavailable
	}
	return b, nil
}

func accountsLocked(shadow []byte) bool {
	return lockedUsers(shadow, "wfremote:", "wfaccess:", "wfconnect:")
}

func lockedUsers(shadow []byte, names ...string) bool {
	for _, name := range names {
		found := false
		for line := range bytes.SplitSeq(shadow, []byte{'\n'}) {
			v, ok := bytes.CutPrefix(line, []byte(name))
			if !ok {
				continue
			}
			if found || len(v) < 2 || v[1] != ':' || (v[0] != 'x' && v[0] != '!' && v[0] != '*') {
				return false
			}
			found = true
		}
		if !found {
			return false
		}
	}
	return true
}

// The low-privilege key worker must be able to repeat the same identity
// check. Do not approve root-only account databases during installation.
func systemAccounts() (accounts, error) {
	passwd, e1 := read("/etc/passwd", 0644)
	group, e2 := read("/etc/group", 0644)
	if e1 != nil || e2 != nil {
		return accounts{}, unavailable
	}
	return serviceAccounts(passwd, group)
}

func verifiedAccounts() (accounts, error) {
	if os.Geteuid() != 0 {
		return accounts{}, unavailable
	}
	a, err := systemAccounts()
	if err != nil {
		return accounts{}, unavailable
	}
	ingress, e1 := read(home+"/account.uid", 0600)
	netIDs, e2 := read(home+"/network.uids", 0600)
	if e1 != nil || e2 != nil {
		return accounts{}, unavailable
	}
	shadow, err := read("/etc/shadow", 0600, 0400, 0640)
	defer clear(shadow)
	if err != nil || !accountsLocked(shadow) {
		return accounts{}, unavailable
	}
	if string(ingress) != fmt.Sprintf("%d\n", a.ingress.uid) ||
		string(netIDs) != fmt.Sprintf("%d:%d %d:%d\n", a.connector.uid, a.connector.gid, a.access.uid, a.access.gid) {
		return accounts{}, unavailable
	}
	return a, nil
}

func CheckAccounts() error {
	_, err := verifiedAccounts()
	return err
}

func (n Network) executable() (*os.File, error) {
	bin, err := secureFile(install+"/wayfinder-remote", 0755)
	if err != nil {
		return nil, unavailable
	}
	digest := sha256.New()
	const maxBinary = 128 << 20
	size, e := io.Copy(digest, io.LimitReader(bin, maxBinary+1))
	if e != nil || size == 0 || size > maxBinary || hex.EncodeToString(digest.Sum(nil)) != n.binary {
		_ = bin.Close()
		return nil, unavailable
	}
	return bin, nil
}

func managedDigest(marker []byte) (string, error) {
	var binary string
	for _, name := range []string{"wayfinder-remote", "service", "owner.html", "owner.js", "owner.css"} {
		hash, rest, ok := bytes.Cut(marker, []byte("  "+name+"\n"))
		if !ok || !digestPattern.Match(hash) {
			return "", unavailable
		}
		if name == "wayfinder-remote" {
			binary = string(hash)
		}
		marker = rest
	}
	if len(marker) != 0 {
		return "", unavailable
	}
	return binary, nil
}

func load() (Network, error) {
	a, e := verifiedAccounts()
	if e != nil {
		return Network{}, unavailable
	}
	if _, e := os.Lstat(home + "/upgrade.pending"); !os.IsNotExist(e) {
		return Network{}, unavailable
	}
	marker, e := read(install+"/managed", 0600)
	hash, err := managedDigest(marker)
	if e != nil || err != nil {
		return Network{}, unavailable
	}
	raw, e := read(OwnerFile, 0600, 0400)
	if e != nil {
		return Network{}, unavailable
	}
	defer clear(raw)
	return loadOwner(raw, a, hash)
}

// Check the required packaged owner settings before requesting any route
// exception. Optional maintenance policy remains the session owner's job.
func loadOwner(raw []byte, a accounts, hash string) (Network, error) {
	var c struct {
		Router  string `json:"router"`
		State   string `json:"state"`
		Pin     string `json:"pin"`
		Listen  string `json:"listen"`
		Console struct {
			Port int    `json:"port"`
			Cert string `json:"cert"`
			Key  string `json:"key"`
		} `json:"console"`
		Issuer     string `json:"issuer"`
		Audience   string `json:"audience"`
		PhoneSetup bool   `json:"phoneSetup"`
		DirectDNS  string `json:"directDNS"`
		IngressUID uint32 `json:"ingressUid"`
	}
	if json.Unmarshal(raw, &c) != nil || !issuerPattern.MatchString(c.Issuer) || !digestPattern.MatchString(c.Audience) ||
		c.IngressUID != a.ingress.uid || !routerPattern.MatchString(c.Router) || !digestPattern.MatchString(c.Pin) ||
		c.State != home+"/state" || c.Listen != "127.0.0.1:24876" || (!c.PhoneSetup && (c.Console.Port < 1024 || c.Console.Port > 65535 || c.Console.Port == 24876 ||
		!filepath.IsAbs(c.Console.Cert) || !filepath.IsAbs(c.Console.Key) || c.Console.Cert == c.Console.Key)) || c.PhoneSetup && (c.Console.Port != 0 || c.Console.Cert != "" || c.Console.Key != "") {
		return Network{}, unavailable
	}
	ns, err := netip.ParseAddr(c.DirectDNS)
	if err != nil || ns.String() != c.DirectDNS || !publicAddress(ns) {
		return Network{}, unavailable
	}
	return Network{users: a, host: strings.TrimPrefix(c.Issuer, "https://"), dns: ns, binary: hash, phone: c.PhoneSetup}, nil
}

// Only the opted-in packaged service receives these variables from procd.
// A missing or ambiguous account must leave ordinary routing unchanged.
func ActiveUIDs() []uint32 {
	if os.Getenv("WAYFINDER_PRODUCT_SESSIONS") != "1" || os.Getenv("WAYFINDER_PRODUCT_SESSION_CONFIG") != OwnerFile {
		return nil
	}
	n, err := load()
	if err != nil {
		// Reserve only the same two locked service identities on a fresh
		// installation. No exemption for the panel, CLI, relay, or LAN.
		if _, e := os.Lstat(OwnerFile); !os.IsNotExist(e) || os.Getenv("WAYFINDER_PHONE_LAN") == "" {
			return nil
		}
		setup, e := SetupAccounts()
		if e != nil {
			return nil
		}
		n = setup.net
	}
	bin, err := n.executable()
	if err != nil {
		return nil
	}
	_ = bin.Close()
	return []uint32{n.users.connector.uid, n.users.access.uid}
}

func publicAddress(a netip.Addr) bool {
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.Is4In6() || a.Zone() != "" {
		return false
	}
	for _, prefix := range []string{"0.0.0.0/8", "100.64.0.0/10", "198.18.0.0/15", "240.0.0.0/4", "2001:2::/48"} {
		if netip.MustParsePrefix(prefix).Contains(a) {
			return false
		}
	}
	return true
}
