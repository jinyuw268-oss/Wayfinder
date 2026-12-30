package strictproxy

import (
	"context"
	"wayfinder/internal/strictprobe"
)

// This is an internal read-only optional supplier owned by the trusted local
// runtime. No default registration, public service or browser input sets it.
type domainWitnessReader interface {
	ReadDomainWitnesses(context.Context, strictprobe.DomainRoundQuery, strictprobe.DomainEvidenceBinding) ([]strictprobe.DomainRuleFact, []strictprobe.DomainRuleFact, error)
}
