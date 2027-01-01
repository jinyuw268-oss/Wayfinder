// Package localsetup implements the fixed LAN-only enrollment channel. A QR
// code is a locator, never an invitation, identity, or grant.
package localsetup

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"syscall"
	"time"
)

const (
	Prefix         = "WAYFINDER-SETUP/1:"
	Port           = "24877"
	maxFrame       = 256 << 10
	MaxSession     = 30 * time.Minute
	handshakeLimit = 30 * time.Second
	preface        = "WAYFINDER-SETUP/1\n"
	protocol       = "wayfinder-setup-v1"
)

var (
	ErrInvalid     = errors.New("invalid local setup request")
	ErrDenied      = errors.New("local authentication refused")
	ErrUnavailable = errors.New("local setup unavailable")
	// ErrConfirmationReplyLost is local evidence of a transport failure
	// after writing a complete confirm. It says nothing about authorization.
	ErrConfirmationReplyLost = errors.New("local confirmation reply lost")
	// ErrPhonesDisconnected is local evidence only. No response bytes were
	// received for the read-only request on the established channel.
	ErrPhonesDisconnected = errors.New("local phone list connection lost")
)

// No URL interpretation, host resolution, alternate port, untrusted proxy,
// IPv4-in-IPv6 form or other service chosen by a QR code.
func ParseLocator(locator string) (netip.AddrPort, error) {
	s, ok := strings.CutPrefix(locator, Prefix)
	target, err := netip.ParseAddrPort(s)
	if !ok || err != nil || target.String() != s || !target.Addr().Is4() ||
		!target.Addr().IsPrivate() || !strings.HasSuffix(s, ":"+Port) {
		return netip.AddrPort{}, ErrInvalid
	}
	return target, nil
}

func Digest(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

type Request struct {
	Action        string `json:"action"`
	DeviceID      string `json:"deviceId,omitempty"`
	Zone          string `json:"zone,omitempty"`
	Ref           string `json:"ref,omitempty"`
	Code          string `json:"code,omitempty"`
	Maintain      bool   `json:"maintain,omitzero"`
	FreeConfirmed bool   `json:"freeConfirmed,omitzero"`
}

func (q Request) Valid() bool {
	switch q.Action {
	case "open", "revoke":
		return Digest(q.DeviceID) && q == (Request{Action: q.Action, DeviceID: q.DeviceID})
	case "confirm":
		return Digest(q.Ref) && Digest(q.DeviceID) && len(q.Code) == 8 && Digest(q.Code+strings.Repeat("0", 56)) && q.Zone == "" && !q.Maintain && !q.FreeConfirmed
	case "select":
		return len(q.Zone) > 0 && len(q.Zone) <= 253 && q == (Request{Action: q.Action, Zone: q.Zone, FreeConfirmed: true})
	case "invite":
		return q == (Request{Action: q.Action, Maintain: q.Maintain})
	case "poll", "start", "cancel", "thaw", "phones":
		return q == (Request{Action: q.Action})
	}
	return false
}

type Phone struct {
	DeviceID     string `json:"deviceId"`
	Alias        string `json:"alias"`
	Role         string `json:"role"`
	RegisteredAt string `json:"registeredAt"`
	Self         bool   `json:"self"`
}

type Details struct {
	Origin      string   `json:"origin"`
	Issuer      string   `json:"issuer"`
	Router      string   `json:"routerId"`
	Pin         string   `json:"pin"`
	ClientID    string   `json:"clientId"`
	Role        string   `json:"role"`
	Scope       []string `json:"scope"`
	Maintenance []string `json:"maintenance"`
}

type Reply struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	*Details
	URL        string   `json:"url,omitempty"`
	Email      string   `json:"email,omitempty"`
	Zones      []string `json:"zones,omitempty"`
	Phones     *[]Phone `json:"phones,omitzero"`
	Invitation string   `json:"invitation,omitempty"`
	Ref        string   `json:"ref,omitempty"`
}

func Failure(reason string) Reply { return Reply{State: "error", Reason: reason} }

type Channel struct {
	*tls.Conn
	Pin string
	End time.Time
}

func (c *Channel) Receive() (Request, error) {
	var q Request
	raw, err := readFrame(c, 2048)
	defer clear(raw)
	if err != nil || json.Unmarshal(raw, &q, json.RejectUnknownMembers(true)) != nil || !q.Valid() {
		return Request{}, ErrInvalid
	}
	return q, nil
}
func (c *Channel) Send(out Reply) error { return sendJSON(c, out, false) }
func (c *Channel) Call(q Request) (Reply, error) {
	if !q.Valid() {
		return Reply{}, ErrInvalid
	}
	until := time.Now().Add(20 * time.Second)
	if until.After(c.End) {
		until = c.End
	}
	phones := q.Action == "phones"
	var b []byte
	err := c.SetDeadline(until)
	if err != nil {
		err = transportFailure(err, phones)
	} else if err = sendJSON(c, q, phones); err == nil {
		b, err = readResponseFrame(c, maxFrame, q.Action)
	}
	defer clear(b)
	if err == ErrConfirmationReplyLost || err == ErrPhonesDisconnected && time.Now().Before(c.End) {
		return Reply{}, err
	}
	var r Reply
	if err != nil || json.Unmarshal(b, &r, json.RejectUnknownMembers(true)) != nil || r.State == "" {
		return Reply{}, ErrUnavailable
	}
	if r.State == "ready" || r.State == "frozen" {
		if r.Details == nil || r.Pin != c.Pin {
			return Reply{}, ErrDenied
		}
	} else if r.Details != nil {
		return Reply{}, ErrInvalid
	}
	return r, nil
}

func channel(c *tls.Conn, id [sha256.Size]byte) (*Channel, error) {
	end := time.Now().Add(MaxSession)
	if err := c.SetDeadline(end); err != nil {
		return nil, ErrUnavailable
	}
	return &Channel{c, hex.EncodeToString(id[:]), end}, nil
}

func sendJSON(w io.Writer, x any, phones bool) error {
	b, e := json.Marshal(x)
	defer clear(b)
	if e != nil {
		return ErrInvalid
	}
	return writeFrame(w, b, phones)
}

func frame(w io.Writer, b []byte) error {
	return writeFrame(w, b, false)
}

func transportFailure(err error, phones bool) error {
	// A local cancellation or an expired handle is also checked by the
	// bridge. Do not match protocol/TLS errors or rely on error strings.
	var identity *tls.CertificateVerificationError
	if !phones || errors.Is(err, ErrDenied) || errors.Is(err, ErrInvalid) || errors.As(err, &identity) {
		return ErrUnavailable
	}
	if errors.Is(err, io.ErrClosedPipe) || errors.Is(err, net.ErrClosed) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNABORTED) || errors.Is(err, syscall.ENOTCONN) ||
		errors.Is(err, syscall.ETIMEDOUT) || errors.Is(err, os.ErrDeadlineExceeded) {
		return ErrPhonesDisconnected
	}
	return ErrUnavailable
}

func writeFrame(w io.Writer, b []byte, phones bool) error {
	if len(b) == 0 || len(b) > maxFrame {
		return ErrInvalid
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(b)))
	if n, e := w.Write(header[:]); e != nil || n != len(header) {
		return transportFailure(e, phones)
	}
	if n, e := w.Write(b); e != nil || n != len(b) {
		return transportFailure(e, phones)
	}
	return nil
}
func readFrame(r io.Reader, limit int) ([]byte, error) {
	return readResponseFrame(r, limit, "")
}

func readResponseFrame(r io.Reader, limit int, action string) ([]byte, error) {
	// Never classify an invalid frame, authentication error or failed send
	// as a lost confirmation. A read interrupted mid-frame has no reply.
	readFailure := func(err error) error {
		if action == "confirm" && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
			errors.Is(err, syscall.ECONNRESET) || errors.Is(err, os.ErrDeadlineExceeded)) {
			return ErrConfirmationReplyLost
		}
		return ErrUnavailable
	}
	var h [4]byte
	if count, err := io.ReadFull(r, h[:]); err != nil {
		// Once the peer supplied even part of the frame, a malformed or
		// truncated reply must not look like a disconnected idle channel.
		if count == 0 && action == "phones" {
			return nil, transportFailure(err, true)
		}
		return nil, readFailure(err)
	}
	n := binary.BigEndian.Uint32(h[:])
	if n == 0 || n > uint32(limit) {
		return nil, ErrInvalid
	}
	b := make([]byte, int(n))
	if _, e := io.ReadFull(r, b); e != nil {
		clear(b)
		return nil, readFailure(e)
	}
	return b, nil
}
