package domainpolicy

import "slices"

// LocalPlan is a normalized, immutable policy for one trusted local selection.
// A plan holds no authority to activate the policy and is not a DNS receipt.
type LocalPlan struct {
	matcher *Policy
	rules   Config
}

// BuildLocalPlan copies and normalizes an already trusted input, rejecting the
// whole configuration on an error. Nil with no error is the off state only.
func BuildLocalPlan(cfg Config) (*LocalPlan, error) {
	// Use the same normalization and version as the local review path. No
	// second rule syntax or source is admitted here.
	canonical, err := normalizedLocalRules(cfg)
	if err != nil || canonical.Version == "" {
		return nil, err
	}
	matcher, err := Compile(canonical.Config)
	if err != nil || matcher.LocalVersion() != canonical.Version {
		return nil, ErrInvalidPolicy
	}
	return &LocalPlan{matcher: matcher, rules: canonical.Config}, nil
}

// Version returns the local comparison value. It must not be exported as
// anonymous telemetry or used as proof of a trusted installation.
func (p *LocalPlan) Version() string {
	if p == nil {
		return ""
	}
	return p.matcher.LocalVersion()
}

// Counters returns the amount of configured intent, not the amount enforced.
func (p *LocalPlan) Counters() (configured int, exceptions int) {
	if p == nil {
		return 0, 0
	}
	return len(p.rules.Rules), len(p.rules.Exceptions)
}

func (p *LocalPlan) MatchDNSName(raw string) Match {
	var m *Policy
	if p != nil {
		m = p.matcher
	}
	return m.MatchDNSName(raw)
}

// KernelRules returns a deep copy in version numbering order. It contains
// private owner input for the isolated config compiler, never for display.
func (p *LocalPlan) KernelRules() Config {
	if p == nil {
		return Config{}
	}
	return Config{
		Enabled:    p.rules.Enabled,
		Rules:      slices.Clone(p.rules.Rules),
		Exceptions: slices.Clone(p.rules.Exceptions),
	}
}
