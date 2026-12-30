// Package productwrite owns the private, default-off strict write protocol.
// It does not register an HTTP route, open a socket, or operate a router.
package productwrite

import (
	"bytes"
	"encoding/binary"
	"math"
	"regexp"
	"strconv"

	"wayfinder/internal/remote/changeplan"
)

type Step string

const (
	StepPreview Step = "strict.write.preview"
	StepTrial   Step = "strict.write.trial"
	StepStatus  Step = "strict.write.status"
	StepConfirm Step = "strict.write.confirm"
	StepAbort   Step = "strict.write.abort"
)

var namePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var operationPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{32}$`)
var noncePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

type Command struct {
	Step             Step   `json:"step"`
	Target           string `json:"target"`
	Choice           string `json:"choice"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	OperationID      string `json:"operationId,omitempty"`
	Digest           string `json:"digest,omitempty"`
	IdempotencyKey   string `json:"idempotencyKey,omitempty"`
}

func (c Command) Valid() bool {
	if c.Target == "catalog" || !namePattern.MatchString(c.Target) || !namePattern.MatchString(c.Choice) ||
		c.ExpectedRevision == 0 || c.ExpectedRevision > math.MaxInt64 {
		return false
	}
	if c.Step == StepPreview {
		return c.OperationID == "" && c.Digest == "" && c.IdempotencyKey == ""
	}
	if !operationPattern.MatchString(c.OperationID) || !digestPattern.MatchString(c.Digest) {
		return false
	}
	switch c.Step {
	case StepTrial:
		return len(c.IdempotencyKey) >= 16 && namePattern.MatchString(c.IdempotencyKey)
	case StepStatus, StepConfirm, StepAbort:
		return c.IdempotencyKey == ""
	}
	return false
}

type BeginRequest struct {
	Assertion string  `json:"assertion"`
	DeviceID  string  `json:"deviceId"`
	Command   Command `json:"command"`
}

type SignedRequest struct {
	Assertion   string  `json:"assertion"`
	DeviceID    string  `json:"deviceId"`
	Command     Command `json:"command"`
	ChallengeID string  `json:"challengeId"`
	Signature   string  `json:"signature"`
}

type Challenge struct {
	ID              string  `json:"id"`
	RouterID        string  `json:"routerId"`
	PrincipalDigest string  `json:"principalDigest"`
	DeviceID        string  `json:"deviceId"`
	Generation      uint64  `json:"generation"`
	ExpiresUnixMS   int64   `json:"expiresUnixMs"`
	Command         Command `json:"command"`
}

func (c Challenge) ValidFor(routerID, deviceID string, req Command) bool {
	return namePattern.MatchString(routerID) && digestPattern.MatchString(deviceID) &&
		c.RouterID == routerID && c.DeviceID == deviceID && req.Valid() && c.Command == req &&
		digestPattern.MatchString(c.PrincipalDigest) && noncePattern.MatchString(c.ID) &&
		c.Generation > 0 && c.Generation <= math.MaxInt64 && c.ExpiresUnixMS > 0
}

// SigningBytes is the only device-consent encoding. Each field is length
// prefixed, including empty ones, and integer values are ASCII base ten.
func (c Challenge) SigningBytes() []byte {
	var b bytes.Buffer
	b.WriteString("wayfinder-product-strict-write-v1\x00")
	for _, v := range []string{
		c.RouterID, c.PrincipalDigest, c.DeviceID, strconv.FormatUint(c.Generation, 10),
		string(c.Command.Step), c.Command.Target, c.Command.Choice, strconv.FormatUint(c.Command.ExpectedRevision, 10),
		c.Command.OperationID, c.Command.Digest, c.Command.IdempotencyKey, c.ID, strconv.FormatInt(c.ExpiresUnixMS, 10),
	} {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(v)))
		b.Write(n[:])
		b.WriteString(v)
	}
	return b.Bytes()
}

type Preview struct {
	OperationID   string `json:"operationId"`
	Digest        string `json:"digest"`
	Target        string `json:"target"`
	Before        string `json:"before"`
	After         string `json:"after"`
	Revision      uint64 `json:"revision"`
	RequiredHops  uint8  `json:"requiredHops"`
	ExpiresUnixMS int64  `json:"expiresUnixMs"`
}

type Receipt struct {
	OperationID     string           `json:"operationId"`
	Phase           changeplan.Phase `json:"phase"`
	AtUnixMS        int64            `json:"atUnixMs"`
	ConfirmByUnixMS int64            `json:"confirmByUnixMs,omitempty"`
}

type Result struct {
	Preview *Preview `json:"preview,omitempty"`
	Receipt *Receipt `json:"receipt,omitempty"`
}

func receiptFor(s changeplan.Status) Result {
	if s.ID == "" {
		return Result{}
	}
	w := &Receipt{OperationID: s.ID, Phase: s.Phase, AtUnixMS: s.At.UnixMilli()}
	if s.Phase == changeplan.Trial && !s.ConfirmBy.IsZero() {
		w.ConfirmByUnixMS = s.ConfirmBy.UnixMilli()
	}
	return Result{Receipt: w}
}
