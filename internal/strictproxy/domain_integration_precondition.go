package strictproxy

import (
	"context"
	"errors"
	"time"
)

type domainAdmissionMode uint8

const (
	domainBlocked domainAdmissionMode = iota
	domainLegacy
	domainProtected
)

var (
	errDomainRetirementUnknown   = errors.New("prior domain-policy instance retirement was not confirmed")
	errDomainActivationCancelled = errors.New("domain-policy activation was cancelled")
)

// domainAdmission selects only the existing single-egress integration branch.
// An affirmative disable must be supplied by the trusted owner, never inferred
// from an absent source, a stale receipt, or a cleared in-memory field.
func domainAdmission(previousRequired, sourceKnown, currentRequired, confirmedDisable, pair, maintenance bool) domainAdmissionMode {
	if confirmedDisable && (!sourceKnown || currentRequired) {
		return domainBlocked
	}
	if (previousRequired || currentRequired) && (pair || maintenance) {
		return domainBlocked
	}
	if !sourceKnown {
		if previousRequired || currentRequired {
			return domainBlocked
		}
		return domainLegacy
	}
	if currentRequired {
		return domainProtected
	}
	if previousRequired && !confirmedDisable {
		return domainBlocked
	}
	return domainLegacy
}

// retireDomainInstance never opens admission. A void Close call or a dead
// process is not itself proof that the prior lease was revoked. A failed
// result must retain the manager's blocking transition state.
func retireDomainInstance(parent context.Context, old instance) error {
	if parent == nil || old == nil {
		return errDomainRetirementUnknown
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	defer cancel()
	revocation := old.Lease(ctx, false)
	old.Close(ctx)
	if revocation != nil || old.Alive() || ctx.Err() != nil {
		return errDomainRetirementUnknown
	}
	if parent.Err() != nil {
		return errDomainActivationCancelled
	}
	return nil
}
