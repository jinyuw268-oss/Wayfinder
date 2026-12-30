// Package domainpolicy evaluates opt-in, confirmed DNS names for one local strict
// device. It is a matcher, not a resolver, traffic gate, or refusal receipt.
package domainpolicy

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/netip"
	"sort"
	"strings"
)

const MaxRules = 256

var ErrInvalidPolicy = errors.New("invalid strict device domain policy")

type Scope uint8

const (
	Exact Scope = iota + 1
	// Descendants excludes the configured name itself.
	Descendants
)

type Rule struct {
	Name  string
	Scope Scope
}

// Rules and Exceptions are owner-provided. Exceptions apply to an exact
// recognized name within this optional policy only, and never grant networking.
type Config struct {
	Enabled    bool
	Rules      []Rule
	Exceptions []string
}

type Outcome uint8

const (
	Unrecognized Outcome = iota
	NotConfigured
	Unmatched
	Excepted
	WouldDeny
)

// Rules are numbered within a version; zero means no matching rule.
// WouldDeny is policy intent, never proof that a query was actually refused.
type Match struct {
	Outcome Outcome
	RuleID  uint16
}

// Policy is immutable after compilation. It is scoped by its future owner;
// it does not accept a device identifier supplied by untrusted input.
type Policy struct {
	exact       map[string]uint16
	descendants map[string]uint16
	exceptions  map[string]struct{}
	version     string
}

// Compile normalizes the entire configuration or refuses it without silently
// dropping a rule. No cached or bundled denylist is consulted.
func Compile(cfg Config) (*Policy, error) {
	if len(cfg.Rules) > MaxRules || len(cfg.Exceptions) > MaxRules ||
		len(cfg.Rules)+len(cfg.Exceptions) > MaxRules {
		return nil, ErrInvalidPolicy
	}
	if !cfg.Enabled {
		if len(cfg.Rules)+len(cfg.Exceptions) != 0 {
			return nil, ErrInvalidPolicy
		}
		return &Policy{}, nil
	}
	if len(cfg.Rules) == 0 {
		if len(cfg.Exceptions) != 0 {
			return nil, ErrInvalidPolicy
		}
		return &Policy{}, nil
	}
	ordered := make([]Rule, 0, len(cfg.Rules))
	for _, rule := range cfg.Rules {
		n, ok := canonicalName(rule.Name)
		if !ok || (rule.Scope != Exact && rule.Scope != Descendants) {
			return nil, ErrInvalidPolicy
		}
		ordered = append(ordered, Rule{Name: n, Scope: rule.Scope})
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Name == ordered[j].Name {
			return ordered[i].Scope < ordered[j].Scope
		}
		return ordered[i].Name < ordered[j].Name
	})
	p := &Policy{
		exact: make(map[string]uint16), descendants: make(map[string]uint16),
		exceptions: make(map[string]struct{}),
	}
	h := sha256.New()
	_, _ = h.Write([]byte("wayfinder.strict-dns.matcher.v1\x00"))
	for i, rule := range ordered {
		if i > 0 && ordered[i-1] == rule {
			return nil, ErrInvalidPolicy
		}
		ids := p.exact
		if rule.Scope == Descendants {
			ids = p.descendants
		}
		ids[rule.Name] = uint16(i + 1)
		_, _ = h.Write([]byte{byte(rule.Scope)})
		_, _ = h.Write([]byte(rule.Name))
		_, _ = h.Write([]byte{0})
	}
	names := make([]string, 0, len(cfg.Exceptions))
	for _, raw := range cfg.Exceptions {
		name, ok := canonicalName(raw)
		if !ok || p.ruleFor(name) == 0 {
			return nil, ErrInvalidPolicy
		}
		if _, found := p.exceptions[name]; found {
			return nil, ErrInvalidPolicy
		}
		p.exceptions[name] = struct{}{}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		_, _ = h.Write([]byte{3})
		_, _ = h.Write([]byte(name))
		_, _ = h.Write([]byte{0})
	}
	p.version = hex.EncodeToString(h.Sum(nil))
	return p, nil
}

// LocalVersion identifies this normalized rule set within local control state.
// It is not a secret hash: do not expose it as an anonymized DNS list.
func (p *Policy) LocalVersion() string {
	if p == nil {
		return ""
	}
	return p.version
}

// MatchDNSName accepts the QName of one recognized DNS question only. A caller
// must not infer that an IP address, opaque session, encrypted resolver, or
// incomplete observation was filtered because a different name matched.
func (p *Policy) MatchDNSName(raw string) Match {
	name, ok := canonicalName(raw)
	if !ok {
		return Match{Outcome: Unrecognized}
	}
	if p.LocalVersion() == "" {
		return Match{Outcome: NotConfigured}
	}
	id := p.ruleFor(name)
	if id == 0 {
		return Match{Outcome: Unmatched}
	}
	if _, ok := p.exceptions[name]; ok {
		return Match{Outcome: Excepted, RuleID: id}
	}
	return Match{Outcome: WouldDeny, RuleID: id}
}

func (p *Policy) ruleFor(name string) uint16 {
	if id := p.exact[name]; id != 0 {
		return id
	}
	for {
		_, suffix, hasLabel := strings.Cut(name, ".")
		if !hasLabel {
			return 0
		}
		if id := p.descendants[suffix]; id != 0 {
			return id
		}
		name = suffix
	}
}

// This contract accepts ASCII LDH names, including explicitly provided A-labels,
// not URLs, raw Unicode, underscores, top-level scopes, IP literals, or wildcard
// shorthand. A single final dot is the DNS root delimiter. It does not turn
// Unicode look-alikes, percent escapes, or alternate dot characters into a match.
func canonicalName(raw string) (string, bool) {
	if len(raw) == 0 || len(raw) > 254 {
		return "", false
	}
	s := strings.TrimSuffix(raw, ".")
	if len(s) < 3 || len(s) > 253 || !strings.Contains(s, ".") {
		return "", false
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return "", false
	}
	labels := strings.Split(s, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", false
		}
		for i := 0; i < len(label); i++ {
			b := label[i]
			if !asciiLetter(b) && (b < '0' || b > '9') && b != '-' {
				return "", false
			}
		}
	}
	last := labels[len(labels)-1]
	for i := 0; i < len(last); i++ {
		if asciiLetter(last[i]) {
			return strings.ToLower(s), true
		}
	}
	return "", false
}

func asciiLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}
