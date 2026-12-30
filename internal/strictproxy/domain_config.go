package strictproxy

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
	"wayfinder/internal/strictpolicy/domainpolicy"
)

type domainKernelValidator func(context.Context, []byte) error

// Local approved association, not a runtime assertion. It is bound only to
// the fresh child and is never transmitted to the child.
type domainLaunchExpectation struct {
	key        domainpolicy.ActivationKey
	generation uint64
	version    string
}

var errDomainConfigUnsupported = errors.New("独立内核无法验证域名保护规则")

// buildConfigWithDomainPlan uses the legacy configuration as its exact base.
// Its validator must verify the tuple against the pinned kernel parser before
// returning the parsed configuration. Neither it nor this builder installs it.
func buildConfigWithDomainPlan(ctx context.Context, doc *settings.Document, d model.StrictDevice, nodes []ports.NodeDefinition, resolve resolveHost, plan *domainpolicy.LocalPlan, validate domainKernelValidator) (kernelConfig, error) {
	if plan == nil {
		return buildConfigBase(ctx, doc, d, nodes, resolve)
	}
	if validate == nil || plan.Version() == "" {
		return kernelConfig{}, errDomainConfigUnsupported
	}
	if err := ctx.Err(); err != nil {
		return kernelConfig{}, err
	}
	rules, err := localDNSRules(plan)
	if err != nil {
		return kernelConfig{}, err
	}
	out, err := buildConfigBase(ctx, doc, d, nodes, resolve)
	if err != nil {
		return kernelConfig{}, err
	}
	// Preserve all JSON fields other than adding the optional DNS rule array.
	// Do not regenerate IDs, alter dial/route values, or add another resolver.
	var root map[string]json.RawMessage
	var dns map[string]json.RawMessage
	if json.Unmarshal(out.json, &root) != nil || json.Unmarshal(root["dns"], &dns) != nil ||
		dns == nil || dns["rules"] != nil || string(dns["final"]) != "\"wfs-dns\"" {
		return kernelConfig{}, errDomainConfigUnsupported
	}
	if dns["rules"], err = json.Marshal(rules); err != nil {
		return kernelConfig{}, errDomainConfigUnsupported
	}
	if root["dns"], err = json.Marshal(dns); err != nil {
		return kernelConfig{}, errDomainConfigUnsupported
	}
	if out.json, err = json.Marshal(root); err != nil {
		return kernelConfig{}, errDomainConfigUnsupported
	}
	// The validator cannot overwrite our output or retain an alias. Its
	// diagnostic may contain domain names; don't surface it in device status.
	if validate(ctx, slices.Clone(out.json)) != nil {
		return kernelConfig{}, errDomainConfigUnsupported
	}
	if err := ctx.Err(); err != nil {
		return kernelConfig{}, err
	}
	return out, nil
}

type localDNSRule struct {
	Inbound     []string `json:"inbound"`
	Domain      []string `json:"domain,omitempty"`
	DomainRegex []string `json:"domain_regex,omitempty"`
	Action      string   `json:"action"`
	Server      string   `json:"server,omitempty"`
}

type numberedDNSRule struct {
	number uint16
	scope  domainpolicy.Scope
	name   string
}

// localDNSRules preserves the comparison version's one-based IDs independently
// of the parser's first-match order. The parser config does not export the IDs
// or raw names to telemetry; callers use MatchDNSName for version-local IDs.
func localDNSRules(p *domainpolicy.LocalPlan) ([]localDNSRule, error) {
	cfg := p.KernelRules()
	if !cfg.Enabled || len(cfg.Rules) == 0 {
		return nil, errDomainConfigUnsupported
	}
	ordered := orderedDNSRules(p)
	return compileOrderedDNSRules(cfg.Exceptions, ordered)
}

func orderedDNSRules(p *domainpolicy.LocalPlan) []numberedDNSRule {
	cfg := p.KernelRules()
	ordered := make([]numberedDNSRule, 0, len(cfg.Rules))
	for i, r := range cfg.Rules {
		ordered = append(ordered, numberedDNSRule{uint16(i + 1), r.Scope, r.Name})
	}
	slices.SortFunc(ordered, func(a, b numberedDNSRule) int {
		if a.scope != b.scope {
			return int(a.scope) - int(b.scope) // Exact wins even under a deeper descendant.
		}
		if a.scope == domainpolicy.Descendants {
			x, y := strings.Count(a.name, "."), strings.Count(b.name, ".")
			if x != y {
				return y - x // Deeper suffix wins for descendants.
			}
		}
		return int(a.number) - int(b.number)
	})
	return ordered
}

func compileOrderedDNSRules(exceptions []string, ordered []numberedDNSRule) ([]localDNSRule, error) {
	rules := make([]localDNSRule, 0, len(exceptions)+len(ordered))
	for _, name := range exceptions {
		// Exception means use this session's ordinary protected DNS server.
		// It never selects the direct outbound, local DNS, or another device.
		rules = append(rules, localDNSRule{Inbound: []string{"device-in"}, Domain: []string{name}, Action: "route", Server: "wfs-dns"})
	}
	for _, r := range ordered {
		v := localDNSRule{Inbound: []string{"device-in"}, Action: "reject"}
		switch r.scope {
		case domainpolicy.Exact:
			v.Domain = []string{r.name}
		case domainpolicy.Descendants:
			// There must be at least one valid ASCII LDH label before the
			// suffix. A naked suffix, wildcards, and invalid DNS spellings
			// must not match. The pinned DNS parser supplies a single
			// wire-limited QName without the final root delimiter.
			v.DomainRegex = []string{`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+` + regexp.QuoteMeta(r.name) + `$`}
		default:
			return nil, errDomainConfigUnsupported
		}
		rules = append(rules, v)
	}
	return rules, nil
}
