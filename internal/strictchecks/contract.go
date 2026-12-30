// Package strictchecks contains the local-only strict-device check contract.
// It does not install a handler, change routing, or start network probes.
package strictchecks

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	Format          = "wayfinder-strict-check"
	Version         = 1
	MaxImportBytes  = 128 << 10
	MaxObservations = 128
	MaxWindow       = 2 * time.Minute
	Freshness       = 15 * time.Minute
)

var (
	ErrInvalid         = errors.New("invalid strict check report")
	runID              = regexp.MustCompile(`^[A-Za-z0-9_-]{32}$`)
	targetID           = regexp.MustCompile(`^[a-f0-9]{32}$`)
	utc                = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{1,9})?Z$`)
	isoRegion          = regexp.MustCompile(`^[A-Z]{2}$`)
	language           = regexp.MustCompile(`^[A-Za-z]{2,8}(-[A-Za-z0-9]{1,8}){0,5}$`)
	zone               = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+ /.-]{0,95}$`)
	versionLabel       = regexp.MustCompile(`^[vV]?[0-9]+(\.[0-9]+){0,4}([-+][A-Za-z0-9][A-Za-z0-9.-]*)?$`)
	telemetryKey       = regexp.MustCompile(`^gateway\.telemetry\.(rule_match|control_match)_([0-9]{3})$`)
	syntheticAddresses = []netip.Prefix{
		netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	}
	excludedFieldAddresses = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("240.0.0.0/4"),
	}
)

type Environment string

const (
	Synthetic Environment = "synthetic"
	Field     Environment = "field"
)

type Source string

const (
	GatewayMeasured  Source = "gateway_measured"
	TerminalMeasured Source = "terminal_measured"
	Configuration    Source = "configuration"
	ExternalImport   Source = "external_import"
	ManualRecord     Source = "manual_record"
)

type Status string

const (
	Passed        Status = "passed"
	Failed        Status = "failed"
	Unverified    Status = "unverified"
	NotApplicable Status = "not_applicable"
	Unknown       Status = "unknown"
	NotTested     Status = "not_tested"
	Observed      Status = "observed"
)

type Report struct {
	Format       string        `json:"format"`
	Version      int           `json:"version"`
	RunID        string        `json:"runId"`
	TargetID     string        `json:"targetId"`
	StartedAt    string        `json:"startedAt"`
	CompletedAt  string        `json:"completedAt"`
	Environment  Environment   `json:"environment"`
	Observations []Observation `json:"observations"`
}

type Observation struct {
	ID         string          `json:"id"`
	Source     Source          `json:"source"`
	Status     Status          `json:"status"`
	ObservedAt string          `json:"observedAt"`
	Reason     string          `json:"reason"`
	Observed   json.RawMessage `json:"observed,omitempty"`
	Expected   json.RawMessage `json:"expected,omitempty"`
}

type profile uint8

const (
	profileTerminal profile = iota
	profileManual
	profileGateway
)

type atom uint8

const (
	atomBool atom = iota
	atomIPv4
	atomTimezone
	atomRegion
	atomLanguage
	atomClockReference
	atomNumber
	atomMode
	atomProtocol
	atomTool
	atomToolVersion
	atomExternalMode
)

type rule struct {
	kind     atom
	min, max int64
	source   Source
	network  bool
}

func boolRule(s Source, network bool) rule { return rule{kind: atomBool, source: s, network: network} }
func intRule(s Source, lo, hi int64) rule  { return rule{kind: atomNumber, min: lo, max: hi, source: s} }

var checks = func() map[string]rule {
	out := make(map[string]rule)
	add := func(prefix string, r rule, ids ...string) {
		for _, id := range ids {
			out[prefix+id] = r
		}
	}
	add("terminal.proxy.", boolRule(Configuration, false), "system_enabled", "pac_configured", "winhttp_configured", "clash_running", "mihomo_running", "wintun_installed", "wintun_enabled", "wintun_in_use", "meta_tun_installed", "meta_tun_enabled", "meta_tun_in_use")
	add("terminal.network.", boolRule(Configuration, true), "gateway_matches", "dns_matches")
	add("terminal.network.", boolRule(Configuration, false), "ipv6_address_present", "ipv6_default_route_present")
	add("terminal.network.", boolRule(TerminalMeasured, true), "ipv6_reachable", "ipv6_no_route", "ipv6_block_observed")
	add("terminal.egress.", rule{kind: atomIPv4, source: TerminalMeasured, network: true}, "https_ipv4", "udp_ipv4")
	add("terminal.dns.", rule{kind: atomIPv4, source: TerminalMeasured, network: true}, "a_ipv4")
	add("terminal.dns.", boolRule(TerminalMeasured, true), "fakeip", "aaaa_observed")
	add("terminal.system.", boolRule(Configuration, false), "location_enabled")
	add("terminal.system.", rule{kind: atomTimezone, source: Configuration}, "timezone")
	add("terminal.system.", rule{kind: atomRegion, source: Configuration}, "region")
	add("terminal.system.", rule{kind: atomLanguage, source: Configuration}, "language")
	add("terminal.system.", rule{kind: atomClockReference, source: Configuration}, "clock_reference")
	add("terminal.system.", intRule(Configuration, -840, 840), "utc_offset_minutes")
	add("terminal.system.", intRule(TerminalMeasured, -86400000, 86400000), "clock_offset_ms")
	add("terminal.system.", intRule(TerminalMeasured, 0, 86400000), "clock_uncertainty_ms")
	add("gateway.dns.", boolRule(GatewayMeasured, true), "tcp53", "udp53", "fakeip", "doh_via_expected_path", "first_hop_approved", "cache_interference", "aaaa_observed")
	add("gateway.dns.", rule{kind: atomIPv4, source: GatewayMeasured, network: true}, "a_ipv4")
	add("gateway.egress.", rule{kind: atomIPv4, source: Configuration}, "expected_ipv4")
	add("gateway.egress.", rule{kind: atomIPv4, source: GatewayMeasured, network: true}, "https_ipv4", "udp_ipv4")
	add("gateway.egress.", boolRule(GatewayMeasured, true), "ipv6_reachable", "ipv6_unexpected", "ipv6_no_route", "ipv6_block_observed")
	add("gateway.protection.", boolRule(Configuration, false), "firewall_active", "boot_block", "router_manually_confirmed")
	add("gateway.protection.", boolRule(GatewayMeasured, true), "router_fallback_blocked", "backup_verified", "dual_path_blocked")
	add("gateway.protection.", intRule(Configuration, 0, 86400000), "drill_age_ms")
	add("gateway.protection.", intRule(Configuration, 0, 20000), "lease_remaining_ms")
	add("gateway.protection.", intRule(Configuration, 1, 65535), "active_port")
	add("gateway.protection.", intRule(GatewayMeasured, 0, 86400000), "outage_ms")
	add("gateway.protection.", rule{kind: atomMode, source: Configuration}, "mode")
	add("gateway.protection.", rule{kind: atomProtocol, source: Configuration}, "active_protocol")
	add("gateway.telemetry.", intRule(Configuration, 0, 4096), "configured_count", "active_count", "exception_count")
	add("gateway.telemetry.", intRule(GatewayMeasured, 0, 4096), "verified_denied_count")
	add("external.", rule{kind: atomTool, source: ManualRecord}, "tool")
	add("external.", rule{kind: atomToolVersion, source: ManualRecord}, "version")
	add("external.", rule{kind: atomExternalMode, source: ManualRecord}, "mode")
	add("external.", intRule(ManualRecord, 0, 1000000), "score", "max_score", "warnings", "anomalies")
	return out
}()

func knownCheck(id string) (rule, bool) {
	if r, ok := checks[id]; ok {
		return r, true
	}
	if m := telemetryKey.FindStringSubmatch(id); m != nil {
		n, _ := strconv.Atoi(m[2])
		if n >= 1 && n <= 256 {
			return boolRule(GatewayMeasured, true), true
		}
	}
	return rule{}, false
}

func utcTime(s string) (time.Time, bool) {
	if !utc.MatchString(s) {
		return time.Time{}, false
	}
	t, e := time.Parse(time.RFC3339Nano, s)
	return t, e == nil && !t.IsZero()
}

func contains(options []string, value string) bool {
	for _, candidate := range options {
		if candidate == value {
			return true
		}
	}
	return false
}

func validAtom(r rule, raw json.RawMessage, env Environment) bool {
	v := strings.TrimSpace(string(raw))
	if len(v) == 0 || len(v) > 300 {
		return false
	}
	switch r.kind {
	case atomBool:
		return v == "true" || v == "false"
	case atomNumber:
		n, e := strconv.ParseInt(v, 10, 64)
		return e == nil && n >= r.min && n <= r.max
	}
	var s string
	if v == "null" || json.Unmarshal([]byte(v), &s) != nil {
		return false
	}
	switch r.kind {
	case atomIPv4:
		addr, e := netip.ParseAddr(s)
		if e != nil || !addr.Is4() {
			return false
		}
		testRange := false
		for _, p := range syntheticAddresses {
			if p.Contains(addr) {
				testRange = true
				break
			}
		}
		if env == Synthetic {
			return testRange
		}
		if testRange || !addr.IsGlobalUnicast() || addr.IsPrivate() {
			return false
		}
		for _, p := range excludedFieldAddresses {
			if p.Contains(addr) {
				return false
			}
		}
		return true
	case atomTimezone:
		return zone.MatchString(s) && !strings.Contains(s, "..") && strings.Count(s, "/") <= 2 && !strings.Contains(s, "//")
	case atomRegion:
		return isoRegion.MatchString(s)
	case atomLanguage:
		return len(s) <= 48 && language.MatchString(s)
	case atomClockReference:
		return contains([]string{"system_clock", "windows_time", "local_fallback", "ntp_unspecified"}, s)
	case atomMode:
		return contains([]string{"single", "primary", "backup", "switching", "blocked"}, s)
	case atomProtocol:
		return contains([]string{"reality", "hysteria2", "other"}, s)
	case atomTool:
		return contains([]string{"hgrguard", "other_verified_tool"}, s)
	case atomToolVersion:
		return len(s) <= 40 && versionLabel.MatchString(s)
	case atomExternalMode:
		return contains([]string{"gateway", "redir_host", "other"}, s)
	}
	return false
}

func validStatus(o Observation, r rule, p profile) bool {
	if o.Source != r.source {
		return false
	}
	haveValue := len(o.Observed) > 0
	switch o.Status {
	case Observed:
		return haveValue && ((o.Source == Configuration && contains([]string{"value_read", "rule_counters"}, o.Reason)) ||
			((o.Source == TerminalMeasured || o.Source == GatewayMeasured) && contains([]string{"probe_observed", "blocking_observed", "rule_counters"}, o.Reason)) ||
			(p == profileManual && o.Reason == "manual_entry"))
	case Passed, Failed:
		return p == profileGateway && o.Source == GatewayMeasured && r.network && haveValue &&
			((o.Status == Passed && contains([]string{"check_confirmed", "blocking_observed"}, o.Reason)) ||
				(o.Status == Failed && o.Reason == "mismatch") ||
				(telemetryKey.MatchString(o.ID) && (o.Status == Passed && o.Reason == "prior_confirmed" && string(o.Observed) == "true" ||
					o.Status == Failed && o.Reason == "prior_mismatch" && string(o.Observed) == "false")))
	case NotTested:
		return !haveValue && o.Reason == "not_run"
	case Unknown:
		return !haveValue && contains([]string{"access_denied", "unsupported", "uncorrelated"}, o.Reason)
	case Unverified:
		return !haveValue && (contains([]string{"timeout", "uncorrelated", "expired"}, o.Reason) ||
			p == profileGateway && o.Reason == "no_receipt" && telemetryKey.MatchString(o.ID))
	case NotApplicable:
		// Only trusted gateway configuration may suppress an optional check.
		if !haveValue && p == profileGateway && o.Reason == "policy_not_applicable" {
			return domainTelemetry(o.ID) && !telemetryKey.MatchString(o.ID)
		}
		return !haveValue && p == profileGateway && o.Reason == "policy_absent" &&
			(strings.HasPrefix(o.ID, "gateway.telemetry.") || o.ID == "gateway.protection.backup_verified" || o.ID == "gateway.protection.dual_path_blocked")
	default:
		return false
	}
}

func validate(r Report, p profile) (time.Time, time.Time, error) {
	start, ok := utcTime(r.StartedAt)
	end, okEnd := utcTime(r.CompletedAt)
	if r.Format != Format || r.Version != Version || !runID.MatchString(r.RunID) || !targetID.MatchString(r.TargetID) ||
		!ok || !okEnd || end.Before(start) || end.Sub(start) > MaxWindow || (r.Environment != Field && r.Environment != Synthetic) ||
		r.Observations == nil || !withinReportBudget(r.Observations, p) {
		return time.Time{}, time.Time{}, ErrInvalid
	}
	seen := make(map[string]bool, len(r.Observations))
	for _, o := range r.Observations {
		rule, known := knownCheck(o.ID)
		observed, ok := utcTime(o.ObservedAt)
		belongs := (p == profileTerminal && strings.HasPrefix(o.ID, "terminal.")) ||
			(p == profileManual && strings.HasPrefix(o.ID, "external.")) || (p == profileGateway && strings.HasPrefix(o.ID, "gateway."))
		if !known || !belongs || seen[o.ID] || !ok || observed.Before(start) || observed.After(end) ||
			!validStatus(o, rule, p) || (len(o.Observed) > 0 && !validAtom(rule, o.Observed, r.Environment)) ||
			(len(o.Expected) > 0 && (p != profileGateway || !rule.network || !validAtom(rule, o.Expected, r.Environment))) {
			return time.Time{}, time.Time{}, ErrInvalid
		}
		seen[o.ID] = true
	}
	return start, end, nil
}

// shape rejects duplicate or case-shifted keys before encoding/json's
// tolerant struct matching; values are only scalar atoms or fixed containers.
func shape(b []byte) bool {
	d := json.NewDecoder(bytes.NewReader(b))
	root := map[string]bool{"format": true, "version": true, "runId": true, "targetId": true, "startedAt": true, "completedAt": true, "environment": true, "observations": true}
	row := map[string]bool{"id": true, "source": true, "status": true, "observedAt": true, "reason": true, "observed": true, "expected": true}
	var object func(map[string]bool, bool) bool
	object = func(allowed map[string]bool, rootLevel bool) bool {
		t, e := d.Token()
		if e != nil || t != json.Delim('{') {
			return false
		}
		used := map[string]bool{}
		for d.More() {
			key, e := d.Token()
			k, ok := key.(string)
			if e != nil || !ok || !allowed[k] || used[k] {
				return false
			}
			used[k] = true
			if rootLevel && k == "observations" {
				t, e := d.Token()
				if e != nil || t != json.Delim('[') {
					return false
				}
				n := 0
				for d.More() {
					n++
					if n > MaxObservations || !object(row, false) {
						return false
					}
				}
				t, e = d.Token()
				if e != nil || t != json.Delim(']') {
					return false
				}
			} else {
				t, e := d.Token()
				if e != nil || t == nil {
					return false
				}
				if _, container := t.(json.Delim); container {
					return false
				}
			}
		}
		t, e = d.Token()
		return e == nil && t == json.Delim('}')
	}
	if !object(root, true) {
		return false
	}
	_, e := d.Token()
	return e == io.EOF
}

func parse(in io.Reader, p profile) (Report, error) {
	if in == nil {
		return Report{}, ErrInvalid
	}
	b, e := io.ReadAll(io.LimitReader(in, MaxImportBytes+1))
	if e != nil || len(b) > MaxImportBytes || !utf8.Valid(b) || !shape(b) {
		return Report{}, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var r Report
	if d.Decode(&r) != nil {
		return Report{}, ErrInvalid
	}
	if _, _, e = validate(r, p); e != nil {
		return Report{}, e
	}
	return r, nil
}

// ParseTerminal validates bounded file format and presentation value types.
// It authenticates no device, process, data source or verdict.
func ParseTerminal(r io.Reader) (Report, error) { return parse(r, profileTerminal) }

// ParseManual accepts only the structured v1 entry produced by the local
// UI. This is not an adapter for any third-party format or an authorization.
func ParseManual(r io.Reader) (Report, error) { return parse(r, profileManual) }
