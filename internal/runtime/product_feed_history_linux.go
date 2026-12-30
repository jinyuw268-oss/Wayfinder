//go:build linux

package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"io"
	"log/slog"
	"os"
	"slices"
	"time"

	"golang.org/x/sys/unix"
	"wayfinder/internal/remote"
)

const feedHistoryFile = "feed-history.json"

// History is informational. It cannot grant authority, stage a candidate,
// or recover secrets. A remapped remote ID must not inherit old events.
type feedHistoryRecord struct {
	Source string                    `json:"source"`
	Events []remote.ProductFeedEvent `json:"events"`
}

func (s productFeedSource) historyID() string {
	sum := sha256.Sum256([]byte(s.Target + "\x00" + s.local + "\x00" + s.Host + "\x00" + s.SourceFile))
	return hex.EncodeToString(sum[:])
}

func validFeedHistory(events []remote.ProductFeedEvent, now time.Time) bool {
	if len(events) == 0 || len(events) > 8 {
		return false
	}
	for i, event := range events {
		if event.At.Unix() < 0 || event.At.After(now) || i > 0 && !event.At.Before(events[i-1].At) {
			return false
		}
		switch event.Result {
		case "staged", "published":
			if event.Reason != "" {
				return false
			}
		case "keptPrevious":
			switch event.Reason {
			case "", "invalidCandidate", "unavailable", "storage", "conflict":
			default:
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (b *productFeedBackend) openHistory(dir string) {
	fd, err := openStrictWriteOwnerDirectory(dir, true)
	if err != nil {
		slog.Warn("subscription history directory unavailable")
		return
	}
	b.historyDir = os.NewFile(uintptr(fd), "product feed history")
	if !b.readHistory() {
		slog.Warn("subscription history unavailable")
	}
}

func (b *productFeedBackend) readHistory() bool {
	fd, err := unix.Openat(int(b.historyDir.Fd()), feedHistoryFile, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err == unix.ENOENT
	}
	f := os.NewFile(uintptr(fd), "subscription history")
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Nlink != 1 || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != uint32(os.Geteuid()) || st.Mode&0777 != 0600 || st.Size > 16384 {
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(f, 16385))
	var saved map[string]feedHistoryRecord
	if err != nil || len(raw) > 16384 || json.Unmarshal(raw, &saved, json.RejectUnknownMembers(true)) != nil || len(saved) > 8 {
		return false
	}
	now := time.Now()
	for id, s := range b.sources {
		r, ok := saved[id]
		if ok && r.Source == s.historyID() && validFeedHistory(r.Events, now) {
			b.history[id] = slices.Clone(r.Events)
		}
	}
	return true
}

// Called with b.mu held. The private directory is pinned for the lifetime
// of this backend. Replace one bounded snapshot instead of appending forever.
func (b *productFeedBackend) saveHistory() bool {
	if b.historyDir == nil {
		return true
	}
	records := make(map[string]feedHistoryRecord, len(b.history))
	for id, events := range b.history {
		if s, ok := b.sources[id]; ok && validFeedHistory(events, time.Now()) {
			records[id] = feedHistoryRecord{s.historyID(), events}
		}
	}
	raw, err := json.Marshal(records)
	if err != nil || len(raw) > 16384 {
		return false
	}
	dir := int(b.historyDir.Fd())
	const temp = ".feed-history.pending"
	if e := unix.Unlinkat(dir, temp, 0); e != nil && e != unix.ENOENT {
		return false
	}
	fd, err := unix.Openat(dir, temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return false
	}
	f := os.NewFile(uintptr(fd), "subscription history")
	n, w := f.Write(raw)
	syncErr := f.Sync()
	closeErr := f.Close()
	if w != nil || n != len(raw) || syncErr != nil || closeErr != nil || unix.Renameat(dir, temp, dir, feedHistoryFile) != nil {
		_ = unix.Unlinkat(dir, temp, 0)
		return false
	}
	return unix.Fsync(dir) == nil
}
