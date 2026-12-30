package strictproxy

// LocalRoundAuthority must be registered by a trusted, local runtime
// owner. It authorizes the manager-bound read-only measurement only;
// the pair-lease owner, which is separate, is never inferred from it.
type LocalRoundAuthority interface {
	RoundSource
	ApprovedCheckTarget() (opaqueID string, explicit bool)
}

var _ LocalRoundAuthority = (*FixedRoundSource)(nil)
