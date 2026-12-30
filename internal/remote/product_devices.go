package remote

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
	"time"

	"wayfinder/internal/remote/trustprep"
)

const ProductDeviceSubprotocol = "wayfinder-device-v1.1"

type productDeviceRequest struct {
	ID     string `json:"requestId"`
	Action string `json:"action"`
	Target string `json:"deviceId"`
	Code   string `json:"confirmationCode,omitempty"`
}
type productDeviceChallenge struct {
	ID        string   `json:"requestId"`
	Nonce     string   `json:"challengeId"`
	Expiry    int64    `json:"expiresUnixMs"`
	Statement string   `json:"statement"`
	NewDevice string   `json:"newDeviceId,omitempty"`
	Alias     string   `json:"alias,omitempty"`
	Role      string   `json:"role,omitempty"`
	Scope     []string `json:"scope,omitempty"`
}
type productDeviceResult struct {
	ID         string   `json:"requestId"`
	Status     string   `json:"status"`
	NewDevice  string   `json:"newDeviceId,omitempty"`
	Invitation string   `json:"invitation,omitempty"`
	Expiry     int64    `json:"expiresUnixMs,omitzero"`
	Role       string   `json:"role,omitempty"`
	Scope      []string `json:"scope,omitempty"`
}

func (p readSession) deviceCapabilities() []string {
	caps := []string{"device.revoke"}
	if p.lab.replacement && p.lab.store.ProductInvitationEnabled(p.permit) {
		caps = append(caps, "device.invite", "device.confirmInvite")
	}
	return caps
}

func (p readSession) deviceCommand(ctx context.Context, wire *tls.Conn, ready Ready, router string, pub *ecdsa.PublicKey, live func() bool) {
	ready.Capabilities = p.deviceCapabilities()
	if !live() || writeFrame(wire, ready) != nil {
		return
	}
	var request productDeviceRequest
	if readFrame(wire, &request) != nil || !ident.MatchString(request.ID) || !slices.Contains(ready.Capabilities, request.Action) ||
		!hexHash.MatchString(request.Target) || !live() {
		return
	}
	var challenge productDeviceChallenge
	var expected trustprep.ProductReplacement
	store := p.lab.store
	fields := []string{"", router, p.permit.DeviceID(), request.ID, request.Target}
	switch request.Action {
	case "device.revoke":
		if request.Code != "" || !store.CanRevokeProductPhone(p.permit, request.Target) {
			return
		}
		fields[0] = "wayfinder-product-device-revoke-v1"
	case "device.invite":
		if request.Code != "" || !store.CanInviteReplacement(p.permit, request.Target) {
			return
		}
		fields[0] = "wayfinder-product-device-invite-v1"
	case "device.confirmInvite":
		next, err := store.PendingProductReplacement(p.permit, request.Target, request.Code)
		if err != nil {
			return
		}
		expected = next
		challenge.NewDevice, challenge.Alias, challenge.Role, challenge.Scope = next.DeviceID, next.Alias, trustprep.Viewer, next.Scope
		fields[0] = "wayfinder-product-device-confirm-invite-v1"
		fields = append(fields, next.DeviceID, next.Alias, trustprep.Viewer, strings.Join(next.Scope, "|"), request.Code)
	default:
		return
	}
	deadline := time.Now().Add(30 * time.Second)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	challenge.ID, challenge.Nonce, challenge.Expiry = request.ID, randomID(24), deadline.UnixMilli()
	challenge.Statement = strings.Join(append(fields, challenge.Nonce, strconv.FormatInt(challenge.Expiry, 10)), "\n")
	if wire.SetDeadline(deadline) != nil || !live() || writeFrame(wire, challenge) != nil {
		return
	}
	var proof struct {
		ID        string `json:"requestId"`
		Nonce     string `json:"challengeId"`
		Signature string `json:"signature"`
	}
	if readFrame(wire, &proof) != nil || proof.ID != request.ID || proof.Nonce != challenge.Nonce || len(proof.Signature) > 112 {
		return
	}
	signature, err := base64.RawURLEncoding.Strict().DecodeString(proof.Signature)
	sum := sha256.Sum256([]byte(challenge.Statement))
	if err != nil || !ecdsa.VerifyASN1(pub, sum[:], signature) || !live() || time.Now().UnixMilli() >= challenge.Expiry {
		return
	}
	expiring, cancel := context.WithDeadline(ctx, time.UnixMilli(challenge.Expiry))
	defer cancel()
	reply := productDeviceResult{ID: request.ID, Status: "ok"}
	switch request.Action {
	case "device.revoke":
		if store.RevokeProductPhone(expiring, p.permit, request.Target) != nil {
			return
		}
	case "device.invite":
		offer, err := store.IssueProductInvitation(expiring, p.permit, request.Target)
		if err != nil || !live() {
			return
		}
		reply.Invitation, reply.Expiry, reply.Role, reply.Scope = offer.Secret, offer.Expires.UnixMilli(), trustprep.Viewer, offer.Scope
	case "device.confirmInvite":
		if store.ConfirmProductInvitation(expiring, p.permit, request.Target, request.Code, expected) != nil || !live() {
			return
		}
		reply.NewDevice = expected.DeviceID
	default:
		return
	}
	_ = writeFrame(wire, reply)
	_ = wire.CloseWrite()
}
