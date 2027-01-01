package cfsetup

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const apiBase = "https://api.cloudflare.com/client/v4"
const idHex = `[0-9a-f]{32}`
const idUUID = `[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`

var (
	hexID       = regexp.MustCompile(`^` + idHex + `$`)
	uuid        = regexp.MustCompile(`^` + idUUID + `$`)
	bearer      = regexp.MustCompile(`^[A-Za-z0-9._\x7e+/-]+={0,2}$`)
	errRejected = errors.New("cloud request rejected")
	errMissing  = errors.New("cloud resource missing")
	// A transport failure can happen after the service accepted a creation.
	// Do not retry a POST or delete a resource inferred from a search result.
	errUncertain = errors.New("cloud response not confirmed")
)

// Constrain writes independently of the request builders. In particular there
// is no route for billing, orders, SSL purchases, organization changes, or
// updating an application, identity provider, existing record or policy.
const zonePath = `/zones/` + idHex
const accountPath = `/accounts/` + idHex
const dnsPath = zonePath + `/dns_records`
const appPath = accountPath + `/access/apps`
const tunnelPath = accountPath + `/cfd_tunnel`

var operations = map[string]*regexp.Regexp{
	"GET": regexp.MustCompile(`^(?:/user|/zones|` + zonePath + `|` + dnsPath + `(?:/` + idHex + `)?|` +
		accountPath + `/access/(?:organizations|identity_providers)|` + appPath + `(?:/` + idUUID + `(?:/policies)?)?|` +
		tunnelPath + `/` + idUUID + `(?:/(?:configurations|token))?)$`),
	"POST":   regexp.MustCompile(`^(?:` + dnsPath + `|` + appPath + `|` + tunnelPath + `)$`),
	"PUT":    regexp.MustCompile(`^` + tunnelPath + `/` + idUUID + `/configurations$`),
	"DELETE": regexp.MustCompile(`^(?:` + dnsPath + `/` + idHex + `|` + appPath + `/` + idUUID + `|` + tunnelPath + `/` + idUUID + `)$`),
}

type cloud struct {
	client *http.Client
	token  []byte
}

type pageInfo struct {
	Cursor     string `json:"cursor"`
	PrevCursor string `json:"prev_cursor"`
	Page       int    `json:"page"`
	TotalPages int    `json:"total_pages"`
	Count      int    `json:"count"`
	TotalCount int    `json:"total_count"`
}

func safeBearer(v []byte) bool {
	return len(v) >= 16 && len(v) <= 8192 && bearer.Match(v)
}

func (c *cloud) request(ctx context.Context, method, path string, q url.Values, in, out any) (pageInfo, error) {
	var empty pageInfo
	if operations[method] == nil || !operations[method].MatchString(path) ||
		method != "GET" && len(q) > 0 || ((method == "POST" || method == "PUT") != (in != nil)) ||
		!safeBearer(c.token) || ctx.Err() != nil {
		return empty, errRejected
	}
	dst := apiBase + path
	if len(q) > 0 {
		dst += "?" + q.Encode()
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil || len(b) > 16<<10 {
			return empty, errRejected
		}
		body = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, dst, body)
	if err != nil {
		return empty, errRejected
	}
	req.Header.Set("Authorization", "Bearer "+string(c.token))
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return empty, errUncertain
	}
	defer resp.Body.Close()
	if method == "GET" && resp.StatusCode == http.StatusNotFound {
		return empty, errMissing
	}
	if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 408 {
		return empty, errRejected
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return empty, errUncertain
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	defer clear(data)
	if err != nil || len(data) > 2<<20 {
		return empty, errUncertain
	}
	var reply struct {
		Success bool             `json:"success"`
		Errors  []jsontext.Value `json:"errors"`
		Result  jsontext.Value   `json:"result"`
		Info    pageInfo         `json:"result_info"`
	}
	if json.Unmarshal(data, &reply) != nil || !reply.Success || len(reply.Errors) != 0 {
		return empty, errUncertain
	}
	defer clear(reply.Result)
	if out != nil && (len(reply.Result) == 0 || reply.Result.Kind() == 'n' || json.Unmarshal(reply.Result, out) != nil) {
		return empty, errUncertain
	}
	return reply.Info, nil
}

func (c *cloud) get(ctx context.Context, path string, out any) error {
	_, err := c.request(ctx, "GET", path, nil, nil, out)
	return err
}

// Refuse incomplete inventories instead of silently overlooking a conflicting
// host or policy on a later page. Keep memory bounded on small routers.
func list[T any](ctx context.Context, c *cloud, path string) ([]T, error) {
	const perPage = 50
	var all []T
	for page := 1; page <= 20; page++ {
		var entries []T
		info, err := c.request(ctx, "GET", path, url.Values{"page": {strconv.Itoa(page)}, "per_page": {"50"}}, nil, &entries)
		if err != nil || info.Cursor != "" || info.PrevCursor != "" || info.Page != 0 && info.Page != page || info.Count != 0 && info.Count != len(entries) ||
			info.TotalPages < 0 || info.TotalCount < 0 || len(entries) > perPage {
			return nil, errRejected
		}
		all = append(all, entries...)
		if info.TotalPages == 0 && info.TotalCount == 0 && len(entries) >= perPage {
			return nil, errRejected
		}
		if info.TotalPages != 0 && page >= info.TotalPages || info.TotalPages == 0 && info.TotalCount <= len(all) {
			if info.TotalCount != 0 && len(all) != info.TotalCount {
				return nil, errRejected
			}
			return all, nil
		}
		if len(entries) == 0 {
			return nil, errRejected
		}
	}
	return nil, errRejected
}

var domain = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
var localPart = regexp.MustCompile(`^[A-Za-z0-9_+%.'-]{1,64}$`)

func (c *cloud) owner(ctx context.Context) (string, string) {
	var u struct {
		Email     string `json:"email"`
		Suspended bool   `json:"suspended"`
		MFA       bool   `json:"two_factor_authentication_enabled"`
	}
	if c.get(ctx, "/user", &u) != nil || u.Suspended {
		return "", "account"
	}
	local, host, ok := strings.Cut(u.Email, "@")
	if !ok || len(u.Email) > 254 || !domain.MatchString(strings.ToLower(host)) || !localPart.MatchString(local) ||
		strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return "", "account"
	}
	if !u.MFA {
		return "", "account_mfa"
	}
	return u.Email, ""
}

type zone struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Paused  bool   `json:"paused"`
	State   string `json:"status"`
	Account struct {
		ID string `json:"id"`
	} `json:"account"`
	Plan struct {
		ID    string   `json:"legacy_id"`
		Price *float64 `json:"price"`
	} `json:"plan"`
}

func (z zone) eligible() bool {
	return z.State == "active" && !z.Paused && z.Type == "full" && z.Plan.ID == "free" && z.Plan.Price != nil && *z.Plan.Price == 0 &&
		hexID.MatchString(z.ID) && hexID.MatchString(z.Account.ID) && len(z.Name) <= 170 &&
		domain.MatchString(z.Name) && !strings.HasSuffix(z.Name, ".cloudflareaccess.com") && z.Name != "cloudflareaccess.com"
}

func (c *cloud) zones(ctx context.Context) (map[string]zone, string) {
	records, err := list[zone](ctx, c, "/zones")
	if err != nil {
		return nil, "account"
	}
	result := make(map[string]zone)
	for _, z := range records {
		if !z.eligible() {
			continue
		}
		if _, dup := result[z.Name]; dup {
			return nil, "zone"
		}
		result[z.Name] = z
	}
	if len(result) == 0 {
		return nil, "free_required"
	}
	return result, ""
}
