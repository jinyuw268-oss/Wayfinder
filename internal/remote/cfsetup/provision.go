package cfsetup

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	json "encoding/json/v2"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Keep the creation receipt independent of settings that may be rejected
// during readback. A malformed grant must still roll back this exact app.
type appReceipt struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Domain string `json:"domain"`
}

type tunnel struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name"`
	Source string `json:"config_src,omitempty"`
	Remote *bool  `json:"remote_config,omitempty"`
}

// config_src supersedes remote_config. A legacy response may only have
// the boolean. Never accept an unknown source or conflicting settings.
func (t tunnel) managed() bool {
	switch t.Source {
	case "cloudflare":
		return t.Remote == nil || *t.Remote
	case "":
		return t.Remote != nil && *t.Remote
	default:
		return false
	}
}

type dnsRecord struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Comment string `json:"comment"`
	TTL     int    `json:"ttl"`
	Proxied bool   `json:"proxied"`
}

type enforcement struct {
	Required bool     `json:"required"`
	Team     string   `json:"teamName"`
	Audience []string `json:"audTag"`
}

type options struct {
	Access enforcement `json:"access"`
}

type ingress struct {
	Host    string   `json:"hostname,omitempty"`
	Path    string   `json:"path,omitempty"`
	Service string   `json:"service"`
	Options *options `json:"originRequest,omitempty"`
}

type routing struct {
	Config struct {
		Ingress []ingress `json:"ingress"`
		Private *struct {
			Enabled bool `json:"enabled"`
		} `json:"warp-routing,omitempty"`
	} `json:"config"`
}

func route(host, team, aud string) routing {
	var result routing
	result.Config.Ingress = []ingress{
		{Host: host, Path: "^/api/wayfinder/v1/remote/session$", Service: "http://127.0.0.1:24876",
			Options: &options{Access: enforcement{Required: true, Team: team, Audience: []string{aud}}}},
		{Service: "http_status:404"},
	}
	return result
}

func (got routing) matches(want routing) bool {
	if got.Config.Private != nil && got.Config.Private.Enabled || len(got.Config.Ingress) != 2 {
		return false
	}
	first, last := got.Config.Ingress[0], got.Config.Ingress[1]
	target := want.Config.Ingress[0]
	if first.Options == nil || first.Host != target.Host || first.Path != target.Path || first.Service != target.Service ||
		last.Host != "" || last.Path != "" || last.Service != "http_status:404" {
		return false
	}
	ac := first.Options.Access
	return ac.Required && ac.Team == target.Options.Access.Team && slices.Equal(ac.Audience, target.Options.Access.Audience)
}

func (c *cloud) vacant(ctx context.Context, endpoint string, z zone) string {
	// A wildcard can already serve this name. Do not silently replace it.
	for _, name := range []string{"wayfinder." + z.Name, "*." + z.Name} {
		var records []dnsRecord
		// Use an exact, first-page cursor search. Offset total_count can
		// describe the entire zone instead of this single DNS name.
		query := url.Values{"name": {name}, "cursor": {""}, "per_page": {"1"}}
		page, err := c.request(ctx, "GET", endpoint, query, nil, &records)
		if err != nil {
			return "cloud"
		}
		if len(records) != 0 || page.Count != 0 || page.Cursor != "" || page.PrevCursor != "" ||
			page.Page < 0 || page.Page > 1 || page.TotalPages < 0 || page.TotalPages > 1 || page.TotalCount < 0 {
			return "conflict"
		}
	}
	return ""
}

func (c *cloud) connectorToken(ctx context.Context, endpoint, account, id string) []byte {
	var token string
	if c.get(ctx, endpoint+"/token", &token) != nil || !safeBearer([]byte(token)) {
		return nil
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(token)
	defer clear(raw)
	if err != nil {
		return nil
	}
	var metadata struct {
		Account string `json:"a"`
		Tunnel  string `json:"t"`
		Secret  []byte `json:"s"`
	}
	err = json.Unmarshal(raw, &metadata)
	defer clear(metadata.Secret)
	if err != nil || metadata.Account != account || metadata.Tunnel != id || len(metadata.Secret) < 32 {
		return nil
	}
	return []byte(token)
}

func sameRecord(got, want dnsRecord) bool {
	return hexID.MatchString(got.ID) && got.Type == want.Type && got.Name == want.Name &&
		strings.TrimSuffix(got.Content, ".") == want.Content && got.Comment == want.Comment && got.Proxied
}

// owned records only identifiers acknowledged in response to this run's
// successful creates, tied to an unpredictable per-run marker.
type owned struct {
	app, tunnel, dns string
	label, host      string
	record           dnsRecord
}

func (c *cloud) rollback(resources owned) bool {
	if resources.app == "" {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	remove := func(endpoint string) bool {
		_, err := c.request(ctx, "DELETE", endpoint, nil, nil, nil)
		return err == nil
	}
	clean := true
	if resources.dns != "" {
		var rec dnsRecord
		clean = c.get(ctx, resources.dns, &rec) == nil && rec.ID == resources.record.ID && sameRecord(rec, resources.record) && remove(resources.dns)
	}
	if resources.tunnel != "" {
		var t tunnel
		if c.get(ctx, resources.tunnel, &t) != nil || !strings.HasSuffix(resources.tunnel, "/"+t.ID) ||
			t.Name != resources.label || !remove(resources.tunnel) {
			// Never drop the Access guard while the Tunnel may still exist.
			return false
		}
	}
	var app appReceipt
	if c.get(ctx, resources.app, &app) != nil || !strings.HasSuffix(resources.app, "/"+app.ID) ||
		app.Name != resources.label || app.Domain != resources.host || !remove(resources.app) {
		return false
	}
	return clean
}

func createFailure(err error) string {
	if err == errRejected {
		return "cloud"
	}
	return "cleanup"
}

func (c *cloud) provision(ctx context.Context, cfg Config, z zone, email string) (code string) {
	if !z.eligible() {
		return "zone"
	}
	zoneEndpoint := "/zones/" + z.ID
	var current zone
	if c.get(ctx, zoneEndpoint, &current) != nil || !current.eligible() || current.ID != z.ID || current.Name != z.Name || current.Account != z.Account {
		return "zone"
	}
	name, code := c.owner(ctx)
	if code != "" {
		return code
	}
	if name != email {
		return "account"
	}
	account := "/accounts/" + z.Account.ID
	records := zoneEndpoint + "/dns_records"
	if reason := c.vacant(ctx, records, z); reason != "" {
		return reason
	}
	host := "wayfinder." + z.Name
	login, reason := c.preflight(ctx, account, host, email)
	if reason != "" {
		return reason
	}
	var nonce [12]byte
	rand.Read(nonce[:])
	label := "wayfinder-" + hex.EncodeToString(nonce[:])
	resources := owned{host: host, label: label}
	defer func() {
		if code != "" && !c.rollback(resources) {
			code = "cleanup"
		}
	}()
	// Create the single-email policy inline, exclusively owned by this app.
	// This is never a PUT to an existing Access application or shared policy.
	apps := account + "/access/apps"
	want := newApplication(label, host, email, login)
	var app appReceipt
	if _, err := c.request(ctx, "POST", apps, nil, want, &app); err != nil {
		return createFailure(err)
	}
	if !uuid.MatchString(app.ID) || app.Name != label || app.Domain != host {
		return "cleanup"
	}
	resources.app = apps + "/" + app.ID
	aud, ok := c.verifyAccess(ctx, resources.app, app.ID, want)
	if !ok {
		return "cloud"
	}

	tunnels := account + "/cfd_tunnel"
	var t tunnel
	if _, err := c.request(ctx, "POST", tunnels, nil, tunnel{Name: label, Source: "cloudflare"}, &t); err != nil {
		return createFailure(err)
	}
	if !uuid.MatchString(t.ID) || t.Name != label {
		return "cleanup"
	}
	resources.tunnel = tunnels + "/" + t.ID
	if !t.managed() {
		return "cloud"
	}
	routes := route(host, login.team, aud)
	endpoint := resources.tunnel + "/configurations"
	if _, err := c.request(ctx, "PUT", endpoint, nil, routes, nil); err != nil {
		return "cloud"
	}
	var actual routing
	if c.get(ctx, endpoint, &actual) != nil || !actual.matches(routes) {
		return "cloud"
	}
	token := c.connectorToken(ctx, resources.tunnel, z.Account.ID, t.ID)
	defer clear(token)
	if len(token) == 0 {
		return "cloud"
	}

	// DNS is published last, after reading back both security boundaries.
	if reason := c.vacant(ctx, records, z); reason != "" {
		return reason
	}
	record := dnsRecord{Type: "CNAME", Name: host, Content: t.ID + ".cfargotunnel.com", TTL: 1, Proxied: true, Comment: label}
	var created dnsRecord
	if _, err := c.request(ctx, "POST", records, nil, record, &created); err != nil {
		return createFailure(err)
	}
	if !sameRecord(created, record) {
		return "cleanup"
	}
	resources.dns = records + "/" + created.ID
	resources.record = created
	var check dnsRecord
	if c.get(ctx, resources.dns, &check) != nil || check.ID != created.ID || !sameRecord(check, record) {
		return "cloud"
	}
	if ctx.Err() != nil {
		return "install"
	}
	if cfg.Install(ctx, Connection{Origin: "https://" + host, Issuer: "https://" + login.team + ".cloudflareaccess.com", Audience: aud, Token: token}) != nil {
		return "install"
	}
	return ""
}
