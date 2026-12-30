package strictproxy

import (
	"os"
	"path/filepath"
)

// preparePairConfig owns only a directory it just created, and only the
// config inode installed by its writer. It never recursively cleans a tree.
func preparePairConfig(dir string, raw []byte, write func(string, []byte, os.FileMode, bool) (os.FileInfo, error)) (func(), error) {
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(parent); err != nil || !info.IsDir() {
		if err == nil {
			err = os.ErrInvalid
		}
		return nil, err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	ownedDir, err := os.Lstat(dir)
	if err != nil || !ownedDir.IsDir() {
		if err == nil {
			err = os.ErrInvalid
		}
		return nil, err
	}
	path := filepath.Join(dir, "config.json")
	var ownedFile os.FileInfo
	remove := func() {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || !os.SameFile(ownedDir, info) {
			return
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return
		}
		defer root.Close()
		if info, err := root.Stat("."); err != nil || !os.SameFile(ownedDir, info) {
			return
		}
		if info, err := root.Lstat("config.json"); ownedFile != nil && err == nil && info.Mode().IsRegular() && os.SameFile(ownedFile, info) {
			_ = root.Remove("config.json")
		}
		if info, err := os.Lstat(dir); err == nil && os.SameFile(ownedDir, info) {
			_ = os.Remove(dir) // succeeds only when empty; keep unowned contents
		}
	}
	ready := false
	defer func() {
		if !ready {
			remove()
		}
	}()
	ownedFile, err = write(path, raw, 0600, false)
	if err != nil {
		return nil, err
	}
	if ownedFile == nil {
		return nil, os.ErrInvalid
	}
	ready = true
	return remove, nil
}
