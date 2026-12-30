package domainpolicy

// ActivationKey identifies exactly one trusted single-outlet session. It is a
// comparison value only. It does not authorize enrollment or packet admission.
type ActivationKey struct {
	Device, ActiveNode string
	Config, Instance   uint64
}

type ActivationSnapshot struct {
	Key             ActivationKey
	Known, Required bool
	Generation      uint64
	Plan            *LocalPlan
}

// ActivationReceipt is process-local. The private seal is not reconstructible
// from configuration, a report, a version string or serialized receipt fields.
type ActivationReceipt struct {
	Key        ActivationKey
	Generation uint64
	Version    string
	Installed  bool
	seal       *activationSeal
}

type activationSeal struct{ live bool }

// NewActivationReceipt creates a distinct comparison value, not authority.
// Only the controller that registered the exact result may accept it as current.
func NewActivationReceipt(key ActivationKey, gen uint64, version string) ActivationReceipt {
	if gen == 0 || version == "" {
		return ActivationReceipt{}
	}
	return ActivationReceipt{Key: key, Generation: gen, Version: version, Installed: true, seal: &activationSeal{live: true}}
}

func (r ActivationReceipt) Same(other ActivationReceipt) bool {
	return r.seal != nil && r.seal == other.seal && r.Key == other.Key && r.Generation == other.Generation &&
		r.Version == other.Version && r.Installed && other.Installed
}
