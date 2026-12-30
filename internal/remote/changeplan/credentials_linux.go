//go:build linux

package changeplan

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/unix"
)

// SealedCredentials stores encrypted pending values. Callers supply a
// separate wrapping key; this adapter never creates a service, dials an
// endpoint, reads Wayfinder's credentials, or exports an existing secret.
type SealedCredentials struct {
	mu   sync.Mutex
	dir  *os.File
	lock *os.File
	aead cipher.AEAD
}

const (
	credentialVersion = "WFCS1"
	maxCredential     = 4096
	credentialSlots   = 64
)

func CreateSealedCredentialFixture(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || os.Mkdir(path, 0700) != nil ||
		syncFolder(filepath.Dir(path)) != nil {
		return ErrStore
	}
	_, err := safeDirectory(path)
	return err
}

func OpenSealedCredentialFixture(path string, enabled bool, wrappingKey []byte) (*SealedCredentials, error) {
	if !enabled || len(wrappingKey) != 32 {
		return nil, ErrOff
	}
	var key [32]byte
	copy(key[:], wrappingKey)
	defer clear(key[:])
	if key == ([32]byte{}) {
		return nil, ErrInvalid
	}
	identity, err := safeDirectory(path)
	if err != nil {
		return nil, ErrStore
	}
	dfd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, ErrStore
	}
	dir := os.NewFile(uintptr(dfd), "private credential directory")
	opened, e := dir.Stat()
	if e != nil || !os.SameFile(identity, opened) {
		_ = dir.Close()
		return nil, ErrStore
	}
	lfd, e := unix.Openat(dfd, ".credential.writer", unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0600)
	if e != nil {
		_ = dir.Close()
		return nil, ErrStore
	}
	lock := os.NewFile(uintptr(lfd), "private credential writer")
	if !privateFile(lock) || unix.Flock(lfd, unix.LOCK_EX|unix.LOCK_NB) != nil {
		_ = lock.Close()
		_ = dir.Close()
		return nil, ErrStore
	}
	block, e := aes.NewCipher(key[:])
	if e != nil {
		_ = lock.Close()
		_ = dir.Close()
		return nil, ErrStore
	}
	aead, e := cipher.NewGCM(block)
	if e != nil {
		_ = lock.Close()
		_ = dir.Close()
		return nil, ErrStore
	}
	return &SealedCredentials{dir: dir, lock: lock, aead: aead}, nil
}

func (c *SealedCredentials) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dir == nil {
		return nil
	}
	e := errors.Join(c.lock.Close(), c.dir.Close())
	c.dir, c.lock, c.aead = nil, nil, nil
	return e
}

var refCredential = digestPattern

func credentialAAD(endpoint, ref string) []byte {
	return []byte("wayfinder-test-credential-v1\x00" + endpoint + "\x00" + ref)
}

func (c *SealedCredentials) healthy() bool {
	if c.dir == nil || c.lock == nil || !privateFile(c.lock) {
		return false
	}
	i, err := c.dir.Stat()
	if err != nil || !i.IsDir() || i.Mode().Perm() != 0700 {
		return false
	}
	var d unix.Stat_t
	return unix.Fstat(int(c.dir.Fd()), &d) == nil && d.Uid == uint32(os.Geteuid()) && d.Nlink > 0
}

func (c *SealedCredentials) create(name string, data []byte) error {
	fd, err := unix.Openat(int(c.dir.Fd()), name, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return ErrStore
	}
	file := os.NewFile(uintptr(fd), "private sealed credential")
	n, w := file.Write(data)
	if n != len(data) {
		w = errors.Join(w, io.ErrShortWrite)
	}
	if errors.Join(w, file.Sync(), file.Close(), c.dir.Sync()) != nil {
		return ErrStore // incomplete content is never formatted or released
	}
	return nil
}

// Stage persists only an encrypted candidate under a fresh immutable handle.
// It destroys the caller's byte slice and does not read or replace any active
// configuration. Passing the handle to a transaction does not confer scope.
func (c *SealedCredentials) Stage(ctx context.Context, endpoint string, candidate []byte) (string, error) {
	defer clear(candidate)
	if c == nil || ctx.Err() != nil || !ident.MatchString(endpoint) || len(candidate) == 0 || len(candidate) > maxCredential {
		return "", ErrInvalid
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.healthy() {
		return "", ErrStore
	}
	fd, err := unix.Openat(int(c.dir.Fd()), ".", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", ErrStore
	}
	count := os.NewFile(uintptr(fd), "private credential count")
	names, err := count.Readdirnames(credentialSlots*2 + 2)
	_ = count.Close()
	if (err != nil && !errors.Is(err, io.EOF)) || len(names) > credentialSlots*2 {
		return "", ErrStore
	}
	slots := 0
	for _, n := range names {
		if len(n) == len("secret-")+64 && n[:len("secret-")] == "secret-" {
			slots++
		}
	}
	if slots >= credentialSlots {
		return "", ErrStore
	}
	var random [32]byte
	nonce := make([]byte, c.aead.NonceSize())
	if _, err = rand.Read(random[:]); err != nil {
		return "", ErrStore
	}
	if _, err = rand.Read(nonce); err != nil {
		return "", ErrStore
	}
	ref := hex.EncodeToString(random[:])
	blob := append([]byte(credentialVersion), nonce...)
	blob = c.aead.Seal(blob, nonce, candidate, credentialAAD(endpoint, ref))
	defer clear(blob)
	if ctx.Err() != nil || c.create("secret-"+ref, blob) != nil {
		return "", ErrStore
	}
	return ref, nil
}

func (c *SealedCredentials) useLocked(ctx context.Context, endpoint, ref string, use func([]byte) error) error {
	if !c.healthy() || !ident.MatchString(endpoint) || !refCredential.MatchString(ref) || use == nil || ctx.Err() != nil {
		return ErrEvidence
	}
	var s unix.Stat_t
	if err := unix.Fstatat(int(c.dir.Fd()), "denied-"+ref, &s, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
		return ErrEvidence
	}
	fd, err := unix.Openat(int(c.dir.Fd()), "secret-"+ref, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return ErrEvidence
	}
	file := os.NewFile(uintptr(fd), "private sealed credential")
	defer file.Close()
	if !privateFile(file) || unix.Fstat(fd, &s) != nil || s.Nlink != 1 {
		return ErrEvidence
	}
	limit := len(credentialVersion) + c.aead.NonceSize() + c.aead.Overhead() + maxCredential
	blob, err := io.ReadAll(io.LimitReader(file, int64(limit+1)))
	defer clear(blob)
	n := len(credentialVersion) + c.aead.NonceSize()
	if err != nil || len(blob) <= n+c.aead.Overhead() || len(blob) > limit || string(blob[:len(credentialVersion)]) != credentialVersion {
		return ErrEvidence
	}
	raw, e := c.aead.Open(nil, blob[len(credentialVersion):n], blob[n:], credentialAAD(endpoint, ref))
	if e != nil {
		return ErrEvidence
	}
	defer clear(raw)
	if ctx.Err() != nil || use(raw) != nil || ctx.Err() != nil {
		return ErrEvidence
	}
	return nil
}

// CredentialScope is a local declaration of the exact endpoint and mandatory
// hops for a protected target. Different targets may share an endpoint.
type CredentialScope struct {
	TargetID string
	Endpoint string
	Hops     uint8
}
