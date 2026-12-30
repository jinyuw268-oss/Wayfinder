//go:build linux

package runtime

import (
	"context"
	"log/slog"
	"os"
	"strconv"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/outbound"
	"wayfinder/internal/ports"
	"wayfinder/internal/remote/producttelemetry"
	"wayfinder/internal/settings"
	"wayfinder/internal/strictproxy"
	"wayfinder/internal/subscription"
)

type productObservationModule struct{ close func() error }

func init() {
	m := &productObservationModule{}
	ports.RegisterModule(ports.Module{Name: "remote-product-observations", Order: ports.OrderIntegration + 20, Start: m.start, Stop: m.stop})
}

func (m *productObservationModule) start(ctx context.Context, env *ports.Env) error {
	if os.Getenv("WAYFINDER_PRODUCT_READ_RUNTIME") != "1" {
		return nil
	}
	log := env.Logger
	if log == nil {
		log = slog.Default()
	}
	capture := func(request context.Context) (producttelemetry.Snapshot, error) {
		return productSnapshot(ports.WithHub(request, env.Hub))
	}
	var close func() error
	var e error
	uid, gid := os.Getenv("WAYFINDER_PRODUCT_READ_UID"), os.Getenv("WAYFINDER_PRODUCT_READ_GID")
	if uid != "" || gid != "" {
		u, ue := strconv.Atoi(uid)
		g, ge := strconv.Atoi(gid)
		if ue != nil || ge != nil || strconv.Itoa(u) != uid || strconv.Itoa(g) != gid {
			e = producttelemetry.ErrOff
		} else {
			close, e = producttelemetry.ServeTo(ctx, env.Paths.RunDir, u, g, capture)
		}
	} else {
		close, e = producttelemetry.Serve(ctx, env.Paths.RunDir, capture)
	}
	if e != nil {
		// An optional companion must not make the ordinary panel fail.
		log.Warn("standalone product remote observations remain disabled")
		return nil
	}
	m.close = close
	return nil
}
func (m *productObservationModule) stop(context.Context) error {
	if m.close == nil {
		return nil
	}
	return m.close()
}

func productSnapshot(ctx context.Context) (producttelemetry.Snapshot, error) {
	now := time.Now().UTC()
	s := producttelemetry.Snapshot{Version: 1, At: now}
	if config, e := ports.Use[settings.Store](ctx); e == nil {
		if doc, e := config.Load(ctx); e == nil {
			s.Config = producttelemetry.DescribeSettings(doc)
		}
	}
	if k, e := ports.Use[ports.KernelController](ctx); e == nil {
		if visible, e := k.Status(ctx); e == nil {
			s.Kernel = visible.State
		}
	}
	if items, e := outbound.ProductRouteProbes(ctx, now); e == nil {
		s.Routes = append(s.Routes, items...)
	}
	if l, e := strictproxy.ProductReadStatus(ctx); e == nil && l.Supported && len(l.Devices) <= 512 {
		s.StrictPresent, s.GuardHealthy = true, l.GuardHealthy
		for _, d := range l.Devices {
			if d.LastCheck == nil || d.LastCheck.IsZero() || d.LastCheck.After(now) || d.LastCheck.Before(now.Add(-2*time.Minute)) {
				continue
			}
			state := d.State
			if state == model.StrictReady && !(l.GuardHealthy && d.ResidentGuard) {
				state = model.StrictGuardOnly
			}
			s.Terminals = append(s.Terminals, producttelemetry.Terminal{ID: d.Device.ID, State: state, Observed: d.LastCheck.UTC(), Resident: d.ResidentGuard})
		}
	}
	if list, e := subscription.ProductReadStatus(ctx); e == nil && len(list) <= 512 {
		for _, obj := range list {
			if !obj.Enabled {
				continue
			}
			out := producttelemetry.Subscription{ID: obj.ID, Failed: obj.Status.FailCount > 0 || obj.Status.LastError != ""}
			if obj.Status.UpdatedAt != nil && !obj.Status.UpdatedAt.After(now) &&
				obj.Status.NodeCount >= 0 && obj.Status.NodeCount <= 50000 {
				out.Success = (*obj.Status.UpdatedAt).UTC()
				out.Nodes = obj.Status.NodeCount
			}
			s.Subscriptions = append(s.Subscriptions, out)
		}
	}
	if ctx.Err() != nil || !s.Bound(time.Now()) {
		return producttelemetry.Snapshot{}, producttelemetry.ErrOff
	}
	return s, nil
}
