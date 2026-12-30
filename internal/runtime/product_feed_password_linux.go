//go:build linux

package runtime

import (
	"context"
	"crypto/sha256"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"wayfinder/internal/remote/changeplan"
)

type feedSourcePin struct {
	mu   sync.Mutex
	hash [32]byte
}

func (o *productOperations) StageFeedPassword(ctx context.Context, id string, secret []byte, allow func(context.Context, string) bool) (changeplan.FeedRefreshCandidate, error) {
	defer clear(secret)
	if o.feeds == nil {
		return changeplan.FeedRefreshCandidate{}, changeplan.ErrOff
	}
	return o.feeds.stage(ctx, id, secret, allow)
}

// The owner selects the query key. Preserve every byte of the preapproved
// URL outside that one value, including separate provider signatures.
func rotatedSource(raw, key string, secret []byte) (string, error) {
	if key == "" || !strictWriteOpaque.MatchString(key) || len(secret) == 0 || len(secret) > 1024 || !utf8.Valid(secret) || strings.ContainsAny(string(secret), "\x00\r\n") {
		return "", changeplan.ErrInvalid
	}
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.Fragment != "" || u.User != nil || u.RawQuery == "" {
		return "", changeplan.ErrInvalid
	}
	q, e := url.ParseQuery(u.RawQuery)
	if e != nil || len(q[key]) != 1 || q[key][0] == "" || q[key][0] == string(secret) {
		return "", changeplan.ErrDenied
	}
	parts := strings.Split(u.RawQuery, "&")
	changed := false
	for i, part := range parts {
		name, _, ok := strings.Cut(part, "=")
		if ok && name == key {
			parts[i] = key + "=" + url.QueryEscape(string(secret))
			changed = true
		}
	}
	if !changed {
		return "", changeplan.ErrDenied
	}
	u.RawQuery = strings.Join(parts, "&")
	return u.String(), nil
}

// No subscription or kernel mutation on token rotation. The test fetch must
// first yield the same installed identities. Exchange under a private parent,
// verify both inodes by content and undo on a conflict or durability failure.
func (s productFeedSource) publishCredential(ctx context.Context, expected [32]byte, raw []byte) error {
	if s.pin == nil {
		return changeplan.ErrUnavailable
	}
	s.pin.mu.Lock()
	defer s.pin.mu.Unlock()
	old, e := readRemoteOwnerFile(s.SourceFile)
	defer clear(old)
	if e != nil || sha256.Sum256(old) != s.pin.hash || sha256.Sum256([]byte(strings.TrimSpace(string(old)))) != expected || ctx.Err() != nil {
		return changeplan.ErrConflict
	}
	dir := filepath.Dir(s.SourceFile)
	fd, e := openStrictWriteOwnerDirectory(dir, true)
	if e != nil {
		return changeplan.ErrStore
	}
	defer unix.Close(fd)
	temp, e := os.CreateTemp(dir, ".approved-")
	if e != nil {
		return changeplan.ErrStore
	}
	other := temp.Name()
	remove := true
	defer func() {
		if remove {
			_ = os.Remove(other)
		}
	}()
	n, err := temp.Write(raw)
	syncErr := temp.Sync()
	closeErr := temp.Close()
	if n != len(raw) || err != nil || syncErr != nil || closeErr != nil || ctx.Err() != nil {
		return changeplan.ErrStore
	}
	swap := func() error {
		return unix.Renameat2(fd, filepath.Base(other), fd, filepath.Base(s.SourceFile), unix.RENAME_EXCHANGE)
	}
	if swap() != nil {
		return changeplan.ErrStore
	}
	prior, err := readRemoteOwnerFile(other)
	defer clear(prior)
	current, e := readRemoteOwnerFile(s.SourceFile)
	defer clear(current)
	if err != nil || sha256.Sum256(prior) != s.pin.hash || e != nil || sha256.Sum256(current) != sha256.Sum256(raw) || ctx.Err() != nil || unix.Fsync(fd) != nil {
		if swap() != nil {
			remove = false
			return changeplan.ErrLocal
		}
		_ = unix.Fsync(fd)
		return changeplan.ErrConflict
	}
	s.pin.hash = sha256.Sum256(raw)
	return nil
}
