package producttelemetry

import (
	"context"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/remote/readpreview"
	"wayfinder/internal/settings"
)

// ProductSource consumes only the runtime's structured metadata rather than
// opening a privileged settings file. No update path is exposed.
func ProductSource(ctx context.Context, read Read, refs []readpreview.ApprovedObject) (*readpreview.SettingsSource, func() error, error) {
	if read == nil || ctx.Err() != nil {
		return nil, nil, ErrOff
	}
	life, stop := context.WithCancel(ctx)
	meta := &runtimeMetadata{life: life, get: read}
	if _, e := meta.Load(life); e != nil {
		stop()
		return nil, nil, e
	}
	src, e := readpreview.NewSettingsSource(true, meta, "catalog", refs, Project(read))
	if e != nil {
		stop()
		return nil, nil, e
	}
	return src, func() error { stop(); return nil }, nil
}

type runtimeMetadata struct {
	life context.Context
	get  Read
}

func (m *runtimeMetadata) Load(ctx context.Context) (*settings.Document, error) {
	if m.life.Err() != nil || ctx.Err() != nil {
		return nil, ErrOff
	}
	g, e := m.get(ctx)
	if e != nil || !g.Bound(time.Now()) || g.Config == nil {
		return nil, ErrOff
	}
	v := g.Config
	d := &settings.Document{SchemaVersion: settings.SchemaVersion, Revision: v.Revision}
	for _, o := range v.Groups {
		d.Groups = append(d.Groups, model.Group{ID: o.ID, Hidden: o.Hidden})
	}
	for _, o := range v.Chains {
		d.Chains = append(d.Chains, model.Chain{ID: o.ID, Enabled: o.Enabled})
	}
	for _, id := range v.Terminals {
		d.StrictDevices = append(d.StrictDevices, model.StrictDevice{ID: id})
	}
	for _, o := range v.Subscriptions {
		d.Subscriptions = append(d.Subscriptions, model.Subscription{ID: o.ID, Enabled: o.Enabled})
	}
	return d, nil
}

func (*runtimeMetadata) Update(context.Context, func(*settings.Document) error) (*settings.Document, error) {
	return nil, ErrOff
}

func (m *runtimeMetadata) Subscribe(fn func(settings.Change)) func() {
	ctx, stop := context.WithCancel(m.life)
	go func() {
		t := time.NewTicker(3 * time.Second)
		defer t.Stop()
		var prev int64 = -1
		if d, e := m.Load(ctx); e == nil {
			prev = d.Revision
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				var v int64 = -1
				if d, e := m.Load(ctx); e == nil {
					v = d.Revision
				}
				if v != prev && ctx.Err() == nil {
					prev = v
					fn(settings.Change{Revision: v, Sections: append([]settings.Section(nil), settings.AllSections...)})
				}
			}
		}
	}()
	return stop
}
