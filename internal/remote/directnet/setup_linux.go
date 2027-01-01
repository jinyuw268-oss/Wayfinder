package directnet

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// PhoneAccounts contains only locally pinned, distinct system IDs. Never
// infer authority from the current order of entries in /etc/passwd.
type PhoneAccounts struct {
	Ingress, Connector, Helper, HelperGroup uint32
	net                                     Network
}

func SetupAccounts() (PhoneAccounts, error) {
	a, e := verifiedAccounts()
	if e != nil {
		return PhoneAccounts{}, unavailable
	}
	if _, e = os.Lstat(home + "/upgrade.pending"); !os.IsNotExist(e) {
		return PhoneAccounts{}, unavailable
	}
	passwd, e1 := read("/etc/passwd", 0644)
	group, e2 := read("/etc/group", 0644)
	var helper account
	again, e3 := serviceUsers(passwd, group, &helper)
	if e1 != nil || e2 != nil || e3 != nil || again != a || helper.uid >= 65534 || helper.gid >= 65534 {
		return PhoneAccounts{}, unavailable
	}
	shadow, e := read("/etc/shadow", 0600, 0400, 0640)
	defer clear(shadow)
	if e != nil || !lockedUsers(shadow, "wfsetup:") {
		return PhoneAccounts{}, unavailable
	}
	data, e := read(home+"/phone.uid", 0600)
	if e != nil || string(data) != fmt.Sprintf("%d:%d\n", helper.uid, helper.gid) {
		return PhoneAccounts{}, unavailable
	}
	marker, e := read(install+"/managed", 0600)
	hash, err := managedDigest(marker)
	if e != nil || err != nil {
		return PhoneAccounts{}, unavailable
	}
	return PhoneAccounts{a.ingress.uid, a.connector.uid, helper.uid, helper.gid, Network{users: a, binary: hash, phone: true}}, nil
}

const OwnerService = "/etc/init.d/wayfinder-remote-owner"

// The fixed procd script must still match the root-owned installation.
// No arguments or executable names are taken from a setup request.
func VerifiedOwnerService() bool {
	marker, e := read(install+"/managed", 0600)
	if e != nil {
		return false
	}
	if _, e = managedDigest(marker); e != nil {
		return false
	}
	script, e := read(OwnerService, 0755)
	if e != nil {
		return false
	}
	h := sha256.Sum256(script)
	return strings.Contains(string(marker), "\n"+hex.EncodeToString(h[:])+"  service\n")
}

// One low-privilege LAN relay, tied to the main plugin lifetime. No secret
// material, password files or network administration capability is inherited.
func (p PhoneAccounts) Relay(ctx context.Context, iface string) error {
	if !regexp.MustCompile("^[a-zA-Z0-9_.-]{1,15}$").MatchString(iface) || iface == "lo" {
		return unavailable
	}
	for ctx.Err() == nil {
		current, err := SetupAccounts()
		if err != nil || current != p {
			return unavailable
		}
		f, err := p.net.executable()
		if err != nil {
			return unavailable
		}
		a := p.net.users.ingress
		cmd := exec.CommandContext(ctx, "/proc/self/fd/3", "product-setup", iface)
		cmd.Env = []string{"HOME=/nonexistent", "LANG=C", "GOMAXPROCS=2"}
		cmd.Dir = "/"
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: a.uid, Gid: a.gid, Groups: []uint32{}}, Pdeathsig: unix.SIGKILL}
		cmd.ExtraFiles = []*os.File{f}
		// Pdeathsig is bound to the launching kernel thread.
		runtime.LockOSThread()
		err = cmd.Start()
		_ = f.Close()
		if err != nil {
			runtime.UnlockOSThread()
			return unavailable
		}
		_ = cmd.Wait()
		runtime.UnlockOSThread()
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(5 * time.Second):
		}
	}
	return nil
}
