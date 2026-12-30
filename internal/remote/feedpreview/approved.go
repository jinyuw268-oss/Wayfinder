package feedpreview

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"wayfinder/internal/subscription/format"
)

// ApprovedFeed is provisioned locally, not from a remote request. Callers
// select only its opaque reference. A source cannot inherit the ordinary
// subscription service's certificate, redirect or proxy compatibility options.
type ApprovedFeed struct {
	ref, source string
	hosts       []string
	key         [32]byte
	fetch       func(context.Context, string, []string) (Candidate, error)
	now         func() time.Time
}

func (a *ApprovedFeed) String() string   { return "[private approved feed]" }
func (a *ApprovedFeed) GoString() string { return a.String() }

func NewApprovedFeed(enabled bool, ref, rawSource string, hosts []string, key []byte) (*ApprovedFeed, error) {
	if !enabled || !nodeID.MatchString(ref) || len(key) != 32 {
		return nil, ErrSource
	}
	var local [32]byte
	copy(local[:], key)
	if local == ([32]byte{}) {
		return nil, ErrSource
	}
	p, err := newPolicy(hosts)
	if err != nil {
		return nil, ErrSource
	}
	if _, err = p.check(rawSource); err != nil {
		return nil, ErrSource
	}
	return &ApprovedFeed{ref: ref, source: rawSource, hosts: slices.Clone(hosts), key: local,
		now: time.Now, fetch: func(ctx context.Context, source string, approved []string) (Candidate, error) {
			return FetchLab(ctx, true, source, approved, nil)
		}}, nil
}

func (a *ApprovedFeed) opaque(kind string, val []byte) string {
	m := hmac.New(sha256.New, a.key[:])
	_, _ = m.Write([]byte("wayfinder-approved-feed-v1\x00" + a.ref + "\x00" + kind + "\x00"))
	_, _ = m.Write(val)
	return hex.EncodeToString(m.Sum(nil))
}

// Inventory parses private content with the existing subscription parser. The
// exported inventory contains only keyed identities and aliases derived from
// them, never provider labels, URLs, addresses, keys or credentials. A
// local importer can seed its last-good inventory with this method.
func (a *ApprovedFeed) Inventory(ctx context.Context, raw []byte) (rows []Node, err error) {
	if a == nil || ctx.Err() != nil || len(raw) == 0 || len(raw) > bodyLimit {
		return nil, ErrEmpty
	}
	defer func() {
		if recover() != nil {
			rows, err = nil, ErrIdentity
		}
	}()
	spec, err := format.Read(raw)
	if err != nil || len(spec.Items) == 0 || len(spec.Items) > 4096 {
		return nil, ErrEmpty
	}
	rows = make([]Node, 0, len(spec.Items))
	seen := make(map[string]struct{}, len(spec.Items))
	for _, item := range spec.Items {
		n := item.Entry
		if ctx.Err() != nil || n == nil || n.Port < 1 || n.Port > 65535 || n.Type == "" {
			return nil, ErrIdentity
		}
		host := strings.ToLower(n.Server)
		if ip, e := netip.ParseAddr(host); e == nil {
			if !permittedHostAddress(ip) {
				return nil, ErrIdentity
			}
		} else if len(host) > 253 || !domain.MatchString(host) ||
			strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") ||
			strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".home.arpa") {
			return nil, ErrIdentity
		}
		config, e := format.Outbound(ctx, n, "wayfinder-private-fixed")
		if e != nil || len(config) == 0 || len(config) > 32<<10 {
			clear(config)
			return nil, ErrIdentity
		}
		identity := a.opaque("identity", config)
		clear(config)
		if _, duplicate := seen[identity]; duplicate {
			return nil, ErrIdentity
		}
		seen[identity] = struct{}{}
		endpoint := a.opaque("endpoint", []byte(string(n.Type)+"\x00"+host+"\x00"+strconv.Itoa(n.Port)))
		rows = append(rows, Node{ID: identity, Label: "节点 " + identity[:12], EndpointID: endpoint, IdentityDigest: identity})
	}
	slices.SortFunc(rows, func(x, y Node) int { return strings.Compare(x.ID, y.ID) })
	return rows, nil
}

// Preview never mutates a cache or hands raw content to the transport. The
// old inventory is returned unchanged on the source/format/identity failures
// that must not displace it. A distinct transaction must select a candidate
// after checking the committed version and protection for all affected rows.
func (a *ApprovedFeed) Preview(ctx context.Context, approvedReference string, current Feed) (Feed, error) {
	fallback := func(err error) (Feed, error) {
		return Feed{Rows: slices.Clone(current.Rows), LastSuccess: current.LastSuccess}, err
	}
	if a == nil || approvedReference != a.ref || ctx.Err() != nil {
		return fallback(ErrSource)
	}
	ok, err := a.fetch(ctx, a.source, slices.Clone(a.hosts))
	if err != nil || ctx.Err() != nil {
		if len(ok.content) != 0 {
			clear(ok.content)
		}
		return fallback(ErrSource)
	}
	var desired []Node
	if e := ok.WithBytes(func(data []byte) error {
		var e error
		desired, e = a.Inventory(ctx, data)
		return e
	}); e != nil {
		if e == ErrIdentity {
			return fallback(ErrIdentity)
		}
		return fallback(ErrEmpty)
	}
	observed := a.now().UTC()
	if ctx.Err() != nil || observed.Year() < 2024 || observed.Year() > 2100 {
		return fallback(ErrSource)
	}
	return Compare(current, desired, observed)
}

// PrivateDescription is for a local diagnostic. It never identifies a
// provider, credentials, or the allowed URL in text/log output.
func (a *ApprovedFeed) PrivateDescription() string {
	if a == nil {
		return "[disabled approved feed]"
	}
	u, e := url.Parse(a.source)
	if e != nil || u.Scheme != "https" {
		return "[invalid approved feed]"
	}
	return fmt.Sprintf("[private HTTPS feed; %d approved host(s)]", len(a.hosts))
}
