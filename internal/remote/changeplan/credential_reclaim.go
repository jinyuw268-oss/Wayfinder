package changeplan

import (
	"context"
	"time"
)

// ProductCredentialInventory is implemented only by the product stager.
// The product publisher commits the new value into the owned subscription.
// Its sealed handles are temporary and never name active configurations.
type ProductCredentialInventory interface {
	reclaim(context.Context, time.Time, map[string]bool) error
}

type credentialOwner interface {
	ProductCredentialInventory() ProductCredentialInventory
}

// ReconcileProductCredentials serializes reclamation with the planner,
// durable transitions and rollback. There is no remotely supplied handle,
// time, list of eligible objects or standalone delete action.
func (e *Engine) ReconcileProductCredentials(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.safe(ctx); err != nil {
		return err
	}
	owner, ok := e.backend.(credentialOwner)
	if !ok {
		return nil
	}
	inventory := owner.ProductCredentialInventory()
	if inventory == nil {
		return nil
	}
	now, sane := e.clock()
	if !sane {
		return ErrLocal
	}
	durable, err := e.j.load()
	if err != nil || !validLedger(durable) || len(durable.Records) != len(e.data.Records) {
		return ErrStore
	}
	keep := make(map[string]bool)
	for id, h := range durable.Records {
		live, ok := e.data.Records[id]
		if !ok || h.Plan.Digest != live.Plan.Digest || h.KeyHash != live.KeyHash || h.Status.Phase != live.Status.Phase ||
			!h.Status.At.Equal(live.Status.At) || !h.Status.ConfirmBy.Equal(live.Status.ConfirmBy) {
			return ErrStore
		}
		// Keep every live transaction, including unresolved local holds, and
		// retain complete receipts for the same interval as the journal.
		if !interrupted(h.Status.Phase) && h.Status.Phase != LocalOnly && now.Sub(h.Status.At) >= ResultLifetime {
			continue
		}
		keep[h.Plan.Intent.CandidateID] = true
		for _, ch := range h.Plan.Changes {
			keep[ch.Previous], keep[ch.Next] = true, true
		}
	}
	return inventory.reclaim(ctx, now, keep)
}
