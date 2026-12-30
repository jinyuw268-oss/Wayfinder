//go:build linux

package readpreview

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	json "encoding/json/v2"
	"golang.org/x/sys/unix"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

const metadataLimit = 8 << 20

// ProductSettings opens only the standard Wayfinder settings file selected
// by the local administrator. It neither opens settings.Store for writing nor
// recovers, migrates, creates or reads backups. Only typed metadata is kept.
func ProductSettings(ctx context.Context, explicit bool, path string, refs []ApprovedObject, telemetry SettingsTelemetry) (*SettingsSource, func() error, error) {
	if !explicit || ctx.Err() != nil || !filepath.IsAbs(path) || filepath.Clean(path) != path ||
		filepath.Base(path) != "settings.json" {
		return nil, nil, ErrUnsupported
	}
	parent := filepath.Dir(path)
	canonical, err := filepath.EvalSymlinks(parent)
	if err != nil || canonical != parent {
		return nil, nil, ErrUnavailable
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return nil, nil, ErrUnavailable
	}
	ctx, cancel := context.WithCancel(ctx)
	view := &productMetadataFile{ctx: ctx, root: root, uid: uint32(os.Geteuid())}
	close := func() error {
		cancel()
		return root.Close()
	}
	if _, err = view.Load(ctx); err != nil {
		_ = close()
		return nil, nil, ErrUnavailable
	}
	project, err := NewSettingsSource(true, view, "catalog", refs, telemetry)
	if err != nil {
		_ = close()
		return nil, nil, err
	}
	return project, close, nil
}

type productMetadataFile struct {
	ctx  context.Context
	root *os.Root
	uid  uint32
}

func (m *productMetadataFile) privateSettings(f os.FileInfo) bool {
	if f == nil || !f.Mode().IsRegular() || f.Mode().Perm()&0077 != 0 || f.Size() < 2 || f.Size() > metadataLimit {
		return false
	}
	u, ok := f.Sys().(*syscall.Stat_t)
	return ok && u.Uid == m.uid
}

// No password, imported URL, fingerprint, IP, MAC, or subscription body is
// materialized into a field. Only keys needed for read projection are decoded.
type productObjectMeta struct {
	ID      string `json:"id"`
	Hidden  bool   `json:"hidden"`
	Enabled bool   `json:"enabled"`
}
type productDocMeta struct {
	SchemaVersion int                 `json:"schemaVersion"`
	Revision      int64               `json:"revision"`
	Groups        []productObjectMeta `json:"groups"`
	Chains        []productObjectMeta `json:"chains"`
	StrictDevices []productObjectMeta `json:"strictDevices"`
	Subscriptions []productObjectMeta `json:"subscriptions"`
}

func (m *productMetadataFile) Load(ctx context.Context) (*settings.Document, error) {
	if m.ctx.Err() != nil || ctx.Err() != nil {
		return nil, ErrUnavailable
	}
	const name = "settings.json"
	before, err := m.root.Lstat(name)
	if err != nil || !m.privateSettings(before) {
		return nil, ErrUnavailable
	}
	f, err := m.root.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !m.privateSettings(current) || !os.SameFile(before, current) {
		return nil, ErrUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(f, metadataLimit+1))
	defer clear(raw)
	after, second := m.root.Lstat(name)
	if err != nil || second != nil || int64(len(raw)) != before.Size() || !m.privateSettings(after) ||
		!os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		return nil, ErrUnavailable
	}
	var snapshot productDocMeta
	if err := json.Unmarshal(raw, &snapshot); err != nil || snapshot.SchemaVersion != settings.SchemaVersion ||
		snapshot.Revision < 1 || m.ctx.Err() != nil || ctx.Err() != nil ||
		len(snapshot.Groups)+len(snapshot.Chains)+len(snapshot.StrictDevices)+len(snapshot.Subscriptions) > 12000 {
		return nil, ErrUnavailable
	}
	doc := &settings.Document{SchemaVersion: snapshot.SchemaVersion, Revision: snapshot.Revision}
	for _, row := range snapshot.Groups {
		doc.Groups = append(doc.Groups, model.Group{ID: row.ID, Hidden: row.Hidden})
	}
	for _, row := range snapshot.Chains {
		doc.Chains = append(doc.Chains, model.Chain{ID: row.ID, Enabled: row.Enabled})
	}
	for _, row := range snapshot.StrictDevices {
		doc.StrictDevices = append(doc.StrictDevices, model.StrictDevice{ID: row.ID})
	}
	for _, row := range snapshot.Subscriptions {
		doc.Subscriptions = append(doc.Subscriptions, model.Subscription{ID: row.ID, Enabled: row.Enabled})
	}
	return doc, nil
}

func (*productMetadataFile) Update(context.Context, func(*settings.Document) error) (*settings.Document, error) {
	return nil, errors.New("product remote projection cannot change local settings")
}

func (m *productMetadataFile) Subscribe(fn func(settings.Change)) func() {
	ctx, cancel := context.WithCancel(m.ctx)
	go func() {
		timer := time.NewTicker(2 * time.Second)
		defer timer.Stop()
		var previous int64 = -1
		if initial, err := m.Load(ctx); err == nil {
			previous = initial.Revision
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				var version int64 = -1
				if next, err := m.Load(ctx); err == nil {
					version = next.Revision
				}
				if previous != version && ctx.Err() == nil {
					previous = version
					fn(settings.Change{Revision: version, Sections: append([]settings.Section(nil), settings.AllSections...)})
				}
			}
		}
	}()
	return cancel
}
