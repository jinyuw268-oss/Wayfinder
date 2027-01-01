package cfsetup

import (
	"bytes"
	json "encoding/json/v2"
	"regexp"
	"slices"
	"strings"
	"time"
)

// cf itself adds offline_access and performs the device-code exchange. This
// integration does not register a third-party OAuth client, copy the official
// client's identifier, intercept a browser callback, or request billing access.
const scopes = "user-details.read zone.read access-app.read access-app.write access-policy.read access-policy.write access-org.read access-idp.read argotunnel.read argotunnel.write dns.read dns.write"

var deviceLink = regexp.MustCompile(`^https://dash\.cloudflare\.com/oauth2/device(?:/verify)?$`)
var deviceCode = regexp.MustCompile(`^[A-Za-z0-9_-]{6,32}$`)

// loginOutput consumes the no-browser prompt on a private pipe. Do not forward
// CLI output, including errors, to the panel, log or system journal.
type loginOutput struct {
	line  []byte
	base  string
	state int
	emit  func(string)
}

func (w *loginOutput) Write(b []byte) (int, error) {
	n := len(b)
	for len(b) > 0 && w.state != 4 {
		part, rest, newline := bytes.Cut(b, []byte{'\n'})
		if len(w.line)+len(part) > 512 {
			return 0, errRejected
		}
		w.line = append(w.line, part...)
		if !newline {
			break
		}
		w.consume(string(bytes.TrimSpace(w.line)))
		clear(w.line)
		w.line = w.line[:0]
		b = rest
	}
	return n, nil
}

func (w *loginOutput) consume(line string) {
	if line == "" {
		return
	}
	switch {
	case w.state == 0 && line == "To authorize cf, please visit:":
		w.state = 1
	case w.state == 1 && deviceLink.MatchString(line):
		w.base = line
		w.state = 2
	case w.state == 2 && line == "and enter the code:":
		w.state = 3
	case w.state == 3 && deviceCode.MatchString(line):
		w.emit(w.base + "?user_code=" + line)
		w.state = 4
	default:
		w.state = 0
	}
}

// The pinned release writes its own default profile as JSON. This is always
// the helper's new, RAM-only profile. Nothing from a user profile is accepted.
func readGrant(data []byte, now time.Time) ([]byte, bool) {
	var p struct {
		Token   string    `json:"oauth_token"`
		Expires time.Time `json:"expiration_time"`
		Scopes  []string  `json:"scopes"`
	}
	if json.Unmarshal(data, &p) != nil || !p.Expires.After(now.Add(time.Minute)) || !safeBearer([]byte(p.Token)) {
		return nil, false
	}
	want := strings.Fields(scopes)
	// OAuth 2.0 section 5.1 permits the server to omit scope when it
	// granted exactly the requested permissions. cf stores [] in that case.
	if p.Scopes == nil {
		return nil, false
	}
	if len(p.Scopes) == 0 {
		return []byte(p.Token), true
	}
	for _, s := range want {
		if !slices.Contains(p.Scopes, s) {
			return nil, false
		}
	}
	for _, s := range p.Scopes {
		if s != "offline_access" && !slices.Contains(want, s) {
			return nil, false
		}
	}
	return []byte(p.Token), true
}
