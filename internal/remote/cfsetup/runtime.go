package cfsetup

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"time"
)

var chunkName = regexp.MustCompile(`^package/dist/[A-Za-z0-9_+-]+\.mjs$`)

func fetchArchive(ctx context.Context, client *http.Client, dir, source string, want pin, files map[string]string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", source, nil)
	if err != nil {
		return errUnavailable
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		return errUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.ContentLength >= 0 && resp.ContentLength != want.size {
		return errUnavailable
	}
	f, err := os.CreateTemp(dir, ".archive-")
	if err != nil {
		return errUnavailable
	}
	defer os.Remove(f.Name())
	defer f.Close()
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, digest), io.LimitReader(resp.Body, want.size+1))
	if err != nil || n != want.size || hex.EncodeToString(digest.Sum(nil)) != want.sha256 {
		return errUnavailable
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return errUnavailable
	}
	return extractArchive(ctx, bufio.NewReader(f), dir, files)
}

// Alpine APK v2 packages are concatenated gzip streams. Ignore the signature
// and control archives after checking the complete pinned file. Only copy the
// required binaries from the final archive to fixed, flat local destinations.
// cf's npm archive consists of one gzip stream instead.
func extractArchive(ctx context.Context, r *bufio.Reader, dir string, files map[string]string) error {
	parts := 3
	if files == nil {
		parts = 1
	}
	for i := 0; i < parts; i++ {
		gz, err := gzip.NewReader(r)
		if err != nil {
			return errUnavailable
		}
		gz.Multistream(false)
		body := &io.LimitedReader{R: gz, N: (64 << 20) + 1}
		if i == parts-1 {
			err = copyMembers(ctx, tar.NewReader(body), dir, files)
		}
		if err == nil {
			_, err = io.Copy(io.Discard, body)
		}
		if closeErr := gz.Close(); err != nil || closeErr != nil || body.N == 0 {
			return errUnavailable
		}
	}
	if _, err := r.Peek(1); err != io.EOF {
		return errUnavailable
	}
	return ctx.Err()
}

func copyMembers(ctx context.Context, r *tar.Reader, dir string, files map[string]string) error {
	copied := 0
	found := map[string]bool{}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return errUnavailable
		}
		name := files[h.Name]
		if files == nil {
			switch h.Name {
			case "package/package.json", "package/bin/cf", "package/dist/index.mjs":
				found[h.Name] = true
				name = h.Name
			default:
				if chunkName.MatchString(h.Name) {
					name = h.Name
				}
			}
		}
		if name == "" {
			continue
		}
		if !filepath.IsLocal(name) || path.Clean(name) != name || h.Typeflag != tar.TypeReg || h.Size <= 0 || h.Size > 56<<20 {
			return errUnavailable
		}
		mode := os.FileMode(0444)
		if name == "node" {
			mode = 0555
		}
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return errUnavailable
		}
		n, err := io.Copy(f, r)
		if err == nil {
			err = f.Chmod(mode)
		}
		if e := f.Close(); err != nil || e != nil || n != h.Size {
			return errUnavailable
		}
		copied++
	}
	if files == nil && len(found) != 3 || files != nil && copied != len(files) {
		return errUnavailable
	}
	return nil
}

func loadRuntime(ctx context.Context, client *http.Client, dir, arch string) error {
	var platform string
	switch arch {
	case "amd64":
		platform = "x86_64"
	case "arm64":
		platform = "aarch64"
	default:
		return errUnavailable
	}
	for _, sub := range []string{"package", "package/bin", "package/dist"} {
		target := filepath.Join(dir, sub)
		if os.Mkdir(target, 0755) != nil || os.Chmod(target, 0755) != nil {
			return errUnavailable
		}
	}
	for _, p := range packages {
		want := p.amd64
		if arch == "arm64" {
			want = p.arm64
		}
		if err := fetchArchive(ctx, client, dir, alpineBase+platform+"/"+p.name, want, p.files); err != nil {
			return err
		}
	}
	return fetchArchive(ctx, client, dir, cliURL, cliPin, nil)
}
