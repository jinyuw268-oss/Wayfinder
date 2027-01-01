package cfsetup

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

var team = regexp.MustCompile(`^([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)\.cloudflareaccess\.com$`)
var audience = regexp.MustCompile(`^[0-9a-f]{64}$`)

type mfa struct {
	Allowed  []string `json:"allowed_authenticators"`
	Disabled bool     `json:"mfa_disabled"`
	Duration string   `json:"session_duration"`
}

type idp struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

// Some endpoints return an IdP UUID with hyphens, others return the
// same 16 bytes as 32 hex digits. Preserve the provider's ID on writes.
func sameProvider(a, b string) bool {
	valid := func(id string) bool { return uuid.MatchString(id) || hexID.MatchString(id) }
	return valid(a) && valid(b) && strings.ReplaceAll(a, "-", "") == strings.ReplaceAll(b, "-", "")
}

type destination struct {
	Type      string           `json:"type"`
	URI       string           `json:"uri"`
	Overrides []jsontext.Value `json:"overrides"`
}

type appInfo struct {
	Policies     []jsontext.Value `json:"policies"`
	ID           string           `json:"id"`
	Type         string           `json:"type"`
	Domain       string           `json:"domain"`
	Hosts        []string         `json:"self_hosted_domains"`
	Destinations []destination    `json:"destinations"`
	Providers    []string         `json:"allowed_idps"`
}

func covers(pattern, host string) bool {
	p := strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(pattern), "https://"), "http://")
	p, _, _ = strings.Cut(p, "/")
	p, _, _ = strings.Cut(p, ":")
	match, err := path.Match(strings.TrimSuffix(p, "."), host)
	return err != nil || match
}

func (a appInfo) overlaps(host string) bool {
	if covers(a.Domain, host) {
		return true
	}
	for _, p := range a.Hosts {
		if covers(p, host) {
			return true
		}
	}
	for _, d := range a.Destinations {
		if covers(d.URI, host) {
			return true
		}
	}
	return false
}

type identity struct {
	team, provider string
	independent    bool
}

// Check only an existing enrollment path. Do not change the customer's
// organization-wide MFA settings, App Launcher policy or identity providers.
func (c *cloud) preflight(ctx context.Context, account, host, email string) (identity, string) {
	var org struct {
		Domain   string `json:"auth_domain"`
		MFA      mfa    `json:"mfa_config"`
		ReadOnly bool   `json:"is_ui_read_only"`
	}
	var none identity
	if err := c.get(ctx, account+"/access/organizations", &org); err != nil {
		if err == errMissing {
			return none, "free_required"
		}
		return none, "cloud"
	}
	parts := team.FindStringSubmatch(org.Domain)
	if len(parts) != 2 {
		return none, "cloud"
	}
	// Dashboard read-only mode is not a plan indicator. Avoid creating
	// resources in a managed organization the user cannot edit in the UI.
	if org.ReadOnly {
		return none, "account"
	}
	apps, err := list[appInfo](ctx, c, account+"/access/apps")
	if err != nil {
		return none, "cloud"
	}
	var launcher appInfo
	for _, app := range apps {
		if app.overlaps(host) {
			return none, "conflict"
		}
		if app.Type == "app_launcher" {
			if launcher.ID != "" {
				return none, "launcher"
			}
			launcher = app
		}
	}
	providers, err := list[idp](ctx, c, account+"/access/identity_providers")
	if err != nil {
		return none, "login_mfa"
	}
	var otp, okta []string
	for _, p := range providers {
		if !uuid.MatchString(p.ID) && !hexID.MatchString(p.ID) {
			continue
		}
		switch p.Type {
		case "onetimepin":
			otp = append(otp, p.ID)
		case "okta":
			okta = append(okta, p.ID)
		}
	}
	code := "login_mfa"
	if len(otp) == 1 && slices.Contains(org.MFA.Allowed, "totp") {
		if launcher.Domain == "" && uuid.MatchString(launcher.ID) {
			// A list entry can omit the domain. Resolve only the exact
			// launcher from this account and verify its effective policy.
			var detail appInfo
			if c.get(ctx, account+"/access/apps/"+launcher.ID, &detail) != nil ||
				detail.ID != launcher.ID || detail.Type != "app_launcher" || detail.Domain != org.Domain || detail.overlaps(host) {
				return none, "launcher"
			}
			launcher = detail
		}
		if launcher.Domain == org.Domain && uuid.MatchString(launcher.ID) &&
			(len(launcher.Providers) == 0 || slices.ContainsFunc(launcher.Providers, func(id string) bool { return sameProvider(id, otp[0]) })) &&
			c.enrollmentAllowed(ctx, account+"/access/apps/"+launcher.ID+"/policies", email, launcher.Policies) {
			return identity{team: parts[1], provider: otp[0], independent: true}, ""
		}
		code = "launcher"
	}
	// Cloudflare documents the MFA AMR claim for Okta. Require that exact
	// claim as well as the email. Do not guess between multiple providers.
	if len(okta) == 1 {
		return identity{team: parts[1], provider: okta[0]}, ""
	}
	return none, code
}

type matcher struct {
	Email *struct {
		Value string `json:"email"`
	} `json:"email,omitempty"`
	Domain *struct {
		Value string `json:"domain"`
	} `json:"email_domain,omitempty"`
	Everyone *struct{} `json:"everyone,omitempty"`
}

func (c *cloud) enrollmentAllowed(ctx context.Context, endpoint, email string, raw []jsontext.Value) bool {
	type launcherPolicy struct {
		Decision string           `json:"decision"`
		Include  []jsontext.Value `json:"include"`
		Require  []jsontext.Value `json:"require"`
		Exclude  []jsontext.Value `json:"exclude"`
	}
	// Prefer the policy objects returned with the application. Older
	// responses and reusable policy links need the per-app lookup.
	var records []launcherPolicy
	for _, v := range raw {
		var p launcherPolicy
		if json.Unmarshal(v, &p) != nil || p.Include == nil {
			records = nil
			break
		}
		records = append(records, p)
	}
	if len(records) == 0 {
		var err error
		records, err = list[launcherPolicy](ctx, c, endpoint)
		if err != nil {
			return false
		}
	}
	_, host, _ := strings.Cut(email, "@")
	allowed := false
	for _, p := range records {
		if p.Decision != "allow" {
			return false
		}
		if len(p.Require) != 0 || len(p.Exclude) != 0 {
			continue
		}
		for _, raw := range p.Include {
			var m matcher
			if json.Unmarshal(raw, &m, json.RejectUnknownMembers(true)) != nil {
				continue
			}
			if m.Email != nil && strings.EqualFold(m.Email.Value, email) || m.Domain != nil && strings.EqualFold(m.Domain.Value, host) || m.Everyone != nil {
				allowed = true
			}
		}
	}
	return allowed
}

type dcr struct {
	Enabled   bool     `json:"enabled"`
	Localhost bool     `json:"allow_any_on_localhost"`
	Loopback  bool     `json:"allow_any_on_loopback"`
	Allowed   []string `json:"allowed_uris"`
}

type lifetime struct {
	Token   string `json:"access_token_lifetime"`
	Session string `json:"session_duration"`
}

type oauth struct {
	Grant        lifetime `json:"grant"`
	Enabled      bool     `json:"enabled"`
	Registration dcr      `json:"dynamic_client_registration"`
	Device       struct {
		Enabled bool `json:"enabled"`
	} `json:"device_authorization"`
}

type rule map[string]map[string]string
type policy struct {
	Name       string `json:"name"`
	Decision   string `json:"decision"`
	Include    []rule `json:"include"`
	Require    []rule `json:"require,omitempty"`
	Exclude    []rule `json:"exclude,omitempty"`
	Precedence int    `json:"precedence"`
	MFA        *mfa   `json:"mfa_config,omitempty"`
}

type application struct {
	Hosts        []string      `json:"self_hosted_domains,omitempty"`
	Destinations []destination `json:"destinations,omitempty"`
	ID           string        `json:"id,omitempty"`
	Name         string        `json:"name"`
	Type         string        `json:"type"`
	Domain       string        `json:"domain"`
	Providers    []string      `json:"allowed_idps"`
	Auto         bool          `json:"auto_redirect_to_identity"`
	Visible      bool          `json:"app_launcher_visible"`
	Warp         bool          `json:"allow_authenticate_via_warp"`
	Bypass       bool          `json:"options_preflight_bypass"`
	Session      string        `json:"session_duration"`
	Audience     string        `json:"aud,omitempty"`
	MFA          *mfa          `json:"mfa_config,omitempty"`
	OAuth        oauth         `json:"oauth_configuration"`
	Policies     []policy      `json:"policies,omitempty"`
}

func newApplication(label, host, email string, login identity) application {
	callback := "org.wayfinder.remote://access/callback"
	app := application{
		Name: label, Type: "self_hosted", Domain: host, Providers: []string{login.provider}, Auto: true, Session: "24h",
		OAuth:    oauth{Enabled: true, Grant: lifetime{Token: "15m", Session: "168h"}, Registration: dcr{Enabled: true, Allowed: []string{callback}}},
		Policies: []policy{{Name: label, Decision: "allow", Include: []rule{{"email": {"email": email}}}, Precedence: 1}},
	}
	if login.independent {
		app.MFA = &mfa{Allowed: []string{"totp"}, Duration: "24h"}
	} else {
		app.Policies[0].Require = []rule{{"auth_method": {"auth_method": "mfa"}}}
	}
	return app
}

func oneRule(actual []rule, key, value string) bool {
	return len(actual) == 1 && len(actual[0]) == 1 && len(actual[0][key]) == 1 && actual[0][key][key] == value
}

func within(value string, limit time.Duration) bool {
	duration, err := time.ParseDuration(value)
	return err == nil && duration > 0 && duration <= limit
}

func (a application) singleHost() bool {
	for _, h := range a.Hosts {
		if h != a.Domain {
			return false
		}
	}
	for _, d := range a.Destinations {
		if d.Type != "public" || d.URI != a.Domain || len(d.Overrides) != 0 {
			return false
		}
	}
	return true
}

func independentEnabled(v *mfa) bool {
	return v != nil && !v.Disabled && slices.Equal(v.Allowed, []string{"totp"}) && within(v.Duration, 24*time.Hour)
}

// Verify the effective app and its single inline policy before routing
// any hostname. A registered callback never enables arbitrary localhost URLs.
func (c *cloud) verifyAccess(ctx context.Context, endpoint, id string, want application) (string, bool) {
	var got application
	if c.get(ctx, endpoint, &got) != nil || got.ID != id || !audience.MatchString(got.Audience) ||
		got.Type != want.Type || got.Domain != want.Domain || got.Name != want.Name ||
		len(got.Providers) != 1 || len(want.Providers) != 1 || !sameProvider(got.Providers[0], want.Providers[0]) ||
		!got.singleHost() || got.Warp || got.Bypass || !got.OAuth.Enabled ||
		!within(got.Session, 24*time.Hour) || !within(got.OAuth.Grant.Token, 15*time.Minute) ||
		!within(got.OAuth.Grant.Session, 168*time.Hour) || got.OAuth.Device.Enabled {
		return "", false
	}
	reg := got.OAuth.Registration
	if !reg.Enabled || reg.Localhost || reg.Loopback || !slices.Equal(reg.Allowed, want.OAuth.Registration.Allowed) {
		return "", false
	}
	policies := got.Policies
	if len(policies) == 0 || len(policies) == 1 && policies[0].Include == nil {
		var err error
		policies, err = list[policy](ctx, c, endpoint+"/policies")
		if err != nil {
			return "", false
		}
	}
	if len(policies) != 1 {
		return "", false
	}
	p := policies[0]
	if p.Decision != "allow" || len(p.Exclude) != 0 || !oneRule(p.Include, "email", want.Policies[0].Include[0]["email"]["email"]) {
		return "", false
	}
	if want.MFA != nil {
		if !independentEnabled(got.MFA) || p.MFA != nil && !independentEnabled(p.MFA) || len(p.Require) != 0 {
			return "", false
		}
	} else if !oneRule(p.Require, "auth_method", "mfa") {
		return "", false
	}
	return got.Audience, true
}
