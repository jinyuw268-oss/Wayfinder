//go:build linux

package runtime

import (
	"context"
	"io"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"

	json "encoding/json/v2"
	"golang.org/x/sys/unix"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/remote/productmaintenance"
	"wayfinder/internal/strictproxy"
)

const maxPreviewConfig = 512 << 10

type previewModule struct {
	close   func() error
	backend *strictproxy.ProductMaintenanceBackend
}

type previewChoice struct {
	ID           string        `json:"id"`
	Label        string        `json:"label,omitempty"`
	Exit         model.ExitRef `json:"exit"`
	RequiredHops uint8         `json:"requiredHops"`
	ExpectedIPv4 netip.Addr    `json:"expectedIPv4"`
}

type previewTarget struct {
	RemoteID string          `json:"remoteId"`
	LocalID  string          `json:"localId"`
	Choices  []previewChoice `json:"choices"`
}

func init() {
	m := &previewModule{}
	ports.RegisterModule(ports.Module{Name: "remote-product-strict-preview", Order: ports.OrderIntegration + 21, Start: m.start, Stop: m.stop})
}

func previewProvision(data []byte) ([]productmaintenance.Target, []strictproxy.ProductExitApproval, error) {
	var inputs []previewTarget
	if len(data) == 0 || len(data) > maxPreviewConfig ||
		json.Unmarshal(data, &inputs, json.RejectUnknownMembers(true)) != nil ||
		len(inputs) == 0 || len(inputs) > 128 {
		return nil, nil, productmaintenance.ErrOff
	}
	allowed := make([]productmaintenance.Target, 0, len(inputs))
	config := make([]strictproxy.ProductExitApproval, 0, len(inputs))
	for _, choice := range inputs {
		if len(choice.Choices) < 2 || len(choice.Choices) > 16 {
			return nil, nil, productmaintenance.ErrOff
		}
		x := strictproxy.ProductExitApproval{DeviceID: choice.LocalID}
		labels := make([]productmaintenance.Choice, 0, len(choice.Choices))
		for _, c := range choice.Choices {
			if c.Label != "" {
				labels = append(labels, productmaintenance.Choice{ID: c.ID, Label: c.Label})
			}
			x.Choices = append(x.Choices, strictproxy.ProductExitChoice{
				ID: c.ID, Exit: c.Exit, RequiredHops: c.RequiredHops, ExpectedIPv4: c.ExpectedIPv4,
			})
		}
		config = append(config, x)
		allowed = append(allowed, productmaintenance.Target{RemoteID: choice.RemoteID, LocalID: choice.LocalID, Choices: labels})
	}
	return allowed, config, nil
}

func loadPreviewProvision(path string) ([]productmaintenance.Target, []strictproxy.ProductExitApproval, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, nil, productmaintenance.ErrOff
	}
	if resolved, e := filepath.EvalSymlinks(path); e != nil || resolved != path {
		return nil, nil, productmaintenance.ErrOff
	}
	dir := filepath.Dir(path)
	df, e := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, nil, productmaintenance.ErrOff
	}
	defer unix.Close(df)
	var directory unix.Stat_t
	if unix.Fstat(df, &directory) != nil || directory.Uid != 0 || directory.Mode&0022 != 0 {
		return nil, nil, productmaintenance.ErrOff
	}
	fd, e := unix.Openat(df, filepath.Base(path), unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, nil, productmaintenance.ErrOff
	}
	f := os.NewFile(uintptr(fd), "local-product-preview-config")
	defer f.Close()
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Uid != 0 ||
		(stat.Mode&0777 != 0600 && stat.Mode&0777 != 0400) || stat.Size <= 0 || stat.Size > maxPreviewConfig {
		return nil, nil, productmaintenance.ErrOff
	}
	data, e := io.ReadAll(io.LimitReader(f, maxPreviewConfig+1))
	if e != nil {
		return nil, nil, productmaintenance.ErrOff
	}
	return previewProvision(data)
}

func parsePreviewID(value string) (uint32, error) {
	n, e := strconv.ParseUint(value, 10, 30)
	if e != nil || n == 0 || strconv.FormatUint(n, 10) != value {
		return 0, productmaintenance.ErrOff
	}
	return uint32(n), nil
}

func (m *previewModule) start(ctx context.Context, env *ports.Env) error {
	if os.Getenv("WAYFINDER_PRODUCT_STRICT_PREVIEW") != "1" {
		return nil
	}
	log := env.Logger
	if log == nil {
		log = slog.Default()
	}
	// Neither a malformed opt-in nor failed local ownership may affect the
	// ordinary panel. Never log path, route names, or actual choices.
	fail := func() error {
		log.Warn("local product strict-exit preview remains disabled")
		return nil
	}
	uid, ue := parsePreviewID(os.Getenv("WAYFINDER_PRODUCT_STRICT_PREVIEW_UID"))
	gid, ge := parsePreviewID(os.Getenv("WAYFINDER_PRODUCT_STRICT_PREVIEW_GID"))
	if ue != nil || ge != nil || os.Geteuid() != 0 {
		return fail()
	}
	targets, approve, e := loadPreviewProvision(os.Getenv("WAYFINDER_PRODUCT_STRICT_PREVIEW_CONFIG"))
	if e != nil {
		return fail()
	}
	core, e := strictproxy.NewProductMaintenanceBackend(ports.WithHub(ctx, env.Hub),
		strictproxy.ProductMaintenanceOptions{Explicit: true, Approvals: approve})
	if e != nil {
		return fail()
	}
	source, e := productmaintenance.New(true, core, targets)
	if e != nil {
		core.Close()
		return fail()
	}
	stop, e := productmaintenance.ServeTo(ctx, true, env.Paths.RunDir, uid, gid, source)
	if e != nil {
		core.Close()
		return fail()
	}
	m.close, m.backend = stop, core
	return nil
}

func (m *previewModule) stop(context.Context) error {
	if m.close == nil {
		return nil
	}
	e := m.close()
	m.backend.Close()
	m.close, m.backend = nil, nil
	return e
}
