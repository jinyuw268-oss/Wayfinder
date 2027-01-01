//go:build linux

package changeplan

import (
	json "encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

const (
	journalFile = "change-lab-v1.json"
	journalLock = ".change-lab.writer"
	pendingFile = "change-lab.pending"
	maxDisk     = 2 << 20
)

type fileJournal struct {
	dir, expected string
	directory     os.FileInfo
	lock          *os.File
}

// CreateLabJournal will never initialize over existing configuration or backups.
func CreateLabJournal(dir string) error {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || os.Mkdir(dir, 0o700) != nil {
		return ErrStore
	}
	info, err := safeDirectory(dir)
	if err != nil || syncFolder(filepath.Dir(dir)) != nil {
		return ErrStore
	}
	j := &fileJournal{dir: dir, directory: info}
	_, err = j.write(ledger{Version: 1, Records: make(map[string]history)})
	return err
}

// UnusedJournal only inspects an already provisioned journal. It never
// opens a writer, creates a lock, or performs recovery on an old ledger.
func UnusedJournal(dir string) bool {
	st, err := safeDirectory(dir)
	if err != nil {
		return false
	}
	j := fileJournal{dir: dir, directory: st}
	state, err := j.load()
	return err == nil && len(state.Records) == 0
}

// OpenLab is not an installer. If a prior journal write was interrupted the
// adapter must keep independent blocks in place and wait for local recovery.
func OpenLab(dir string, enabled bool, backend LabBackend, auth Authz, proof CheckDeviceConfirmation) (*Engine, func() error, error) {
	if !enabled {
		e, err := newEngine(false, nil, nil, nil, nil)
		return e, func() error { return nil }, err
	}
	info, err := safeDirectory(dir)
	if err != nil {
		return nil, nil, ErrStore
	}
	p := filepath.Join(dir, journalLock)
	fd, err := unix.Open(p, unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, nil, ErrStore
	}
	lock := os.NewFile(uintptr(fd), p)
	if !privateFile(lock) || unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) != nil {
		_ = lock.Close()
		return nil, nil, ErrStore
	}
	j := &fileJournal{dir: dir, directory: info, lock: lock}
	e, err := newEngine(true, j, backend, auth, proof)
	if err != nil {
		_ = lock.Close()
		return nil, nil, err
	}
	close := func() error {
		e.mu.Lock()
		defer e.mu.Unlock()
		if !e.enabled {
			return nil
		}
		e.enabled, e.ready = false, false
		return lock.Close()
	}
	return e, close, nil
}

func safeDirectory(d string) (os.FileInfo, error) {
	if !filepath.IsAbs(d) || filepath.Clean(d) != d {
		return nil, ErrStore
	}
	real, err := filepath.EvalSymlinks(d)
	if err != nil || real != d {
		return nil, ErrStore
	}
	info, err := os.Lstat(d)
	var own unix.Stat_t
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 ||
		unix.Lstat(d, &own) != nil || own.Uid != uint32(os.Geteuid()) {
		return nil, ErrStore
	}
	return info, nil
}

func privateFile(f *os.File) bool {
	st, err := f.Stat()
	var native unix.Stat_t
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o077 == 0 &&
		unix.Fstat(int(f.Fd()), &native) == nil && native.Uid == uint32(os.Geteuid()) && native.Nlink == 1
}

func syncFolder(p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func (j *fileJournal) current() ([]byte, error) {
	return j.readJournal(false)
}

// Only the existing private writer may read a publishing record behind its
// interruption marker. Ordinary load/recovery always goes through current.
func (j *fileJournal) readJournal(publishing bool) ([]byte, error) {
	info, err := safeDirectory(j.dir)
	if err != nil || !os.SameFile(info, j.directory) {
		return nil, ErrStore
	}
	if !publishing {
		if _, err = os.Lstat(filepath.Join(j.dir, pendingFile)); !errors.Is(err, os.ErrNotExist) {
			return nil, ErrStore
		}
	}
	p := filepath.Join(j.dir, journalFile)
	fd, err := unix.Open(p, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, ErrStore
	}
	f := os.NewFile(uintptr(fd), p)
	defer f.Close()
	if !privateFile(f) {
		return nil, ErrStore
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxDisk+1))
	if err != nil || len(raw) == 0 || len(raw) > maxDisk {
		return nil, ErrStore
	}
	return raw, nil
}

func (j *fileJournal) load() (ledger, error) {
	var d ledger
	raw, err := j.current()
	if err != nil || json.Unmarshal(raw, &d, json.RejectUnknownMembers(true)) != nil || !validLedger(d) {
		return ledger{}, ErrStore
	}
	j.expected = checksum(raw)
	return d, nil
}

func (j *fileJournal) save(d ledger) error {
	raw, err := j.current()
	if err != nil || j.expected != checksum(raw) || !validLedger(d) || j.lock == nil || !privateFile(j.lock) {
		return ErrStore
	}
	p := filepath.Join(j.dir, pendingFile)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return ErrStore
	}
	if _, err = f.WriteString("not-safe-for-automatic-replay\n"); err == nil {
		err = f.Sync()
	}
	if end := f.Close(); err == nil {
		err = end
	}
	if err != nil || syncFolder(j.dir) != nil {
		return ErrStore
	}
	expected, err := j.write(d)
	if err != nil {
		return ErrStore
	}
	return j.finishSave(expected)
}

func (j *fileJournal) finishSave(expected string) error {
	// Never clear the pending marker or acknowledge an observed record that
	// differs from the exact bytes produced by this write.
	raw, err := j.readJournal(true)
	if err != nil || checksum(raw) != expected {
		return ErrStore
	}
	if os.Remove(filepath.Join(j.dir, pendingFile)) != nil || syncFolder(j.dir) != nil {
		return ErrStore
	}
	raw, err = j.current()
	if err != nil || checksum(raw) != expected {
		return ErrStore
	}
	j.expected = expected
	return nil
}

func (j *fileJournal) write(d ledger) (string, error) {
	data, err := json.Marshal(d, json.Deterministic(true))
	if err != nil || len(data) > maxDisk || !validLedger(d) {
		return "", ErrStore
	}
	f, err := os.CreateTemp(j.dir, ".change-stage-")
	if err != nil {
		return "", ErrStore
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if end := f.Close(); err == nil {
		err = end
	}
	if err != nil || os.Rename(f.Name(), filepath.Join(j.dir, journalFile)) != nil || syncFolder(j.dir) != nil {
		return "", ErrStore
	}
	return checksum(data), nil
}
