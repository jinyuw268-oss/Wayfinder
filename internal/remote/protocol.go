// Package remote implements the opt-in remote management protocol.
package remote

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"io"
	"regexp"
	"time"
)

const Path = "/api/wayfinder/v1/remote/session"
const Version = 1
const MaxFrame = 256 << 10

var ident = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var hexHash = regexp.MustCompile(`^[a-f0-9]{64}$`)
var errFrame = errors.New("invalid remote frame")

type Hello struct {
	ProtocolMajor int    `json:"protocolMajor"`
	DeviceID      string `json:"deviceId"`
}

type Challenge struct {
	ProtocolMajor int    `json:"protocolMajor"`
	RouterID      string `json:"routerId"`
	DeviceID      string `json:"deviceId"`
	SessionID     string `json:"sessionId"`
	IdentityHash  string `json:"identityHash"`
	Nonce         string `json:"nonce"`
	Expires       string `json:"expiresAt"`
}

type Proof struct {
	Signature string `json:"signature"`
}

type Ready struct {
	ProtocolMajor int      `json:"protocolMajor"`
	ProtocolMinor int      `json:"protocolMinor"`
	RouterID      string   `json:"routerId"`
	SessionID     string   `json:"sessionId"`
	Expires       string   `json:"expiresAt"`
	Capabilities  []string `json:"capabilities"`
}

// Refusal takes the place of Ready when a phone has proven its device key but
// cannot open a session. A caller without that proof never receives it.
type Refusal struct {
	ProtocolMajor int    `json:"protocolMajor"`
	Status        string `json:"status"`
	Error         string `json:"error"`
	Retryable     bool   `json:"retryable"`
}

func timeField(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func randomID(n int) string {
	v := make([]byte, n)
	rand.Read(v)
	return base64.RawURLEncoding.EncodeToString(v)
}

func fingerprint(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

// SigningBytes binds the proof to this version, router, account and session.
// Fields are UTF-8; each has its own unsigned 32-bit big-endian length.
func SigningBytes(c Challenge) []byte {
	out := bytes.NewBufferString("wayfinder-remote-proof-v1\x00")
	for _, s := range []string{c.RouterID, c.DeviceID, c.SessionID, c.IdentityHash, c.Nonce, c.Expires} {
		_ = binary.Write(out, binary.BigEndian, uint32(len(s)))
		out.WriteString(s)
	}
	return out.Bytes()
}

func publicKey(d string) (*ecdsa.PublicKey, string, error) {
	if len(d) > 512 {
		return nil, "", errFrame
	}
	wire, err := base64.RawURLEncoding.DecodeString(d)
	if err != nil || base64.RawURLEncoding.EncodeToString(wire) != d {
		return nil, "", errFrame
	}
	k, err := x509.ParsePKIXPublicKey(wire)
	if err != nil {
		return nil, "", errFrame
	}
	ec, ok := k.(*ecdsa.PublicKey)
	if !ok || ec.Curve != elliptic.P256() {
		return nil, "", errFrame
	}
	return ec, fingerprint(wire), nil
}

func verifyProof(c Challenge, p Proof, k *ecdsa.PublicKey) bool {
	if len(p.Signature) > 112 {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(p.Signature)
	digest := sha256.Sum256(SigningBytes(c))
	return err == nil && ecdsa.VerifyASN1(k, digest[:], sig)
}

func readFrame(r io.Reader, out any) error {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 || n > MaxFrame {
		return errFrame
	}
	raw := make([]byte, n)
	defer clear(raw)
	if _, err := io.ReadFull(r, raw); err != nil {
		return err
	}
	if err := json.Unmarshal(raw, out, json.RejectUnknownMembers(true)); err != nil {
		return errFrame
	}
	return nil
}

func writeFrame(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil || len(b) == 0 || len(b) > MaxFrame {
		return errFrame
	}
	raw := make([]byte, 4, len(b)+4)
	binary.BigEndian.PutUint32(raw, uint32(len(b)))
	raw = append(raw, b...)
	n, err := w.Write(raw)
	if err == nil && n != len(raw) {
		err = io.ErrShortWrite
	}
	return err
}
