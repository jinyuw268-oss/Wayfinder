//go:build linux

package strictproxy

import (
	"context"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/strictchecks"
)

// WithFieldLease pins a single exit or the current pair business instance, settings revision,
// live admission and its issuing generation through a bounded memory callback.
func (c *CheckRuntime) WithFieldLease(ctx context.Context, id string, use func(strictchecks.FieldLease) error) error {
	if c == nil || ctx == nil || ctx.Err() != nil || use == nil || !idPattern.MatchString(id) {
		return errCheckBinding
	}
	srv, err := ports.Use[service](ctx)
	m, ok := srv.(*manager)
	if err != nil || !ok || m == nil {
		return errCheckBinding
	}
	return c.withManagerState(ctx, m, id, func(d model.StrictDevice, rev, serial uint64, v *observed) error {
		if v.view.State != model.StrictReady || !v.view.ResidentGuard || v.fieldGeneration == 0 || !m.now().Before(v.lease) {
			return errCheckBinding
		}
		err := use(strictchecks.FieldLease{Device: id, Node: currentNode(d, v), Config: rev, Instance: serial, Generation: v.fieldGeneration, Until: v.lease})
		if !m.now().Before(v.lease) {
			return errCheckBinding
		}
		return err
	})
}
