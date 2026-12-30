package trustprep

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	json "encoding/json/v2"
)

const stateFile = "trust-v1.json"
const markerFile = "mutation.pending"
const lockFile = ".writer.lock"
const maxStateBytes = 512 << 10

// Init creates a distinct, private trust directory. It never accepts a directory
// from an existing registry, business backup, or prior deployment.
func Init(dir string) error {
	dir = filepath.Clean(dir)
	if !filepath.IsAbs(dir) {
		return ErrUnsafe
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	if _, err := privateDirectory(dir); err != nil {
		return err
	}
	if err := syncParent(filepath.Dir(dir)); err != nil {
		return err
	}
	identity, err := newID(24)
	if err != nil {
		return err
	}
	s := stored{Version: 1, Identity: identity, Revision: 1, Epoch: 1,
		Frozen: true, Devices: make(map[string]Device), Invites: make(map[string]invite)}
	return writeState(dir, s)
}

func privateDirectory(dir string) (os.FileInfo, error) {
	st, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() || !privateMode(st.Mode(), true) {
		return nil, ErrUnsafe
	}
	evaluated, err := filepath.EvalSymlinks(dir)
	if err != nil || !isSamePath(evaluated, dir) {
		return nil, ErrUnsafe
	}
	return st, nil
}

func regularPrivate(path string) (os.FileInfo, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || !privateMode(st.Mode(), false) {
		return nil, ErrUnsafe
	}
	return st, nil
}

func openLock(dir string) (*os.File, error) {
	path := filepath.Join(dir, lockFile)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		a, e := regularPrivate(path)
		if e != nil {
			return nil, e
		}
		f, err = os.OpenFile(path, os.O_RDWR, 0)
		if err == nil {
			b, e := f.Stat()
			if e != nil || !os.SameFile(a, b) {
				f.Close()
				return nil, ErrUnsafe
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if err = takeLock(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func loadState(dir string) (stored, error) {
	var s stored
	if _, err := os.Lstat(filepath.Join(dir, markerFile)); !errors.Is(err, os.ErrNotExist) {
		return s, ErrUnsafe
	}
	path := filepath.Join(dir, stateFile)
	a, err := regularPrivate(path)
	if err != nil {
		return s, err
	}
	if a.Size() > maxStateBytes || a.Size() < 1 {
		return s, ErrUnsafe
	}
	f, err := os.Open(path)
	if err != nil {
		return s, err
	}
	defer f.Close()
	b, err := f.Stat()
	if err != nil || !os.SameFile(a, b) {
		return s, ErrUnsafe
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxStateBytes+1))
	if err != nil || len(raw) > maxStateBytes ||
		json.Unmarshal(raw, &s, json.RejectUnknownMembers(true)) != nil || !validState(s) {
		return s, ErrUnsafe
	}
	return s, nil
}

// Compare canonical disk representations. JSON deliberately normalizes nil
// slices to empty arrays, which is not a change of authorization.
func statesEqual(a, b stored) bool {
	x, e1 := json.Marshal(a, json.Deterministic(true))
	y, e2 := json.Marshal(b, json.Deterministic(true))
	return e1 == nil && e2 == nil && bytes.Equal(x, y)
}

func writeState(dir string, s stored) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if len(raw) > maxStateBytes || !validState(s) {
		return ErrUnsafe
	}
	f, err := os.CreateTemp(dir, ".state-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(append(raw, '\n')); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = replaceDurable(f.Name(), filepath.Join(dir, stateFile)); err != nil {
		return err
	}
	return syncParent(dir)
}

func persist(dir string, s stored) error {
	mark := filepath.Join(dir, markerFile)
	f, err := os.OpenFile(mark, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.WriteString("trust mutation in progress\n"); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = syncParent(dir); err != nil {
		return err
	}
	if err = writeState(dir, s); err != nil {
		return err
	}
	if err = os.Remove(mark); err != nil {
		return err
	}
	return syncParent(dir)
}

func brokenClock(now time.Time) bool {
	y := now.UTC().Year()
	return y < 2024 || y > 2100
}
