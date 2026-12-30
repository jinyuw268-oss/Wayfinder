package localprovider

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

func validWebKeyPath(path string) bool {
	return path != "" && filepath.IsAbs(path) && filepath.Clean(path) == path && filepath.Base(path) != "." &&
		!strings.ContainsAny(path, "\x00\r\n")
}

func existingCanonicalWebKeyDir(path string) bool {
	if !validWebKeyPath(path) {
		return false
	}
	actual, err := filepath.EvalSymlinks(path)
	if err != nil || actual != path {
		return false
	}
	f, err := os.Lstat(path)
	return err == nil && f.IsDir()
}

func disjointWebKeyDirs(a, b string) bool {
	inside := func(dir, candidate string) bool {
		rel, err := filepath.Rel(dir, candidate)
		return err != nil || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
	}
	return !inside(a, b) && !inside(b, a)
}

func existingWebKeyRegistry(dir string) bool {
	// Preprovisioning creates both files in the dedicated directory. Do
	// not enter the provider's writer-open mode on an incomplete directory;
	// this process must not create a registry or bootstrap a writer file.
	for _, leaf := range []string{"factor-registry.json", ".factor-writer"} {
		fi, err := os.Lstat(filepath.Join(dir, leaf))
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0600 {
			return false
		}
	}
	return true
}

// OpenProvisioned is the product-facing verification path. Registration and
// changes to the independent factor stay with the trusted local ceremony.
func OpenProvisioned(ctx context.Context, stateDir, productDir string, profile Profile) (*Provider, error) {
	if ctx == nil || ctx.Err() != nil || !existingCanonicalWebKeyDir(stateDir) || !existingCanonicalWebKeyDir(productDir) ||
		!disjointWebKeyDirs(stateDir, productDir) || !existingWebKeyRegistry(stateDir) {
		return nil, ErrUnavailable
	}
	return Open(ctx, true, false, stateDir, profile, func(context.Context, LocalAction) bool { return false })
}
