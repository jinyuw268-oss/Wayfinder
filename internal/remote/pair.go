package remote

import (
	"context"
	"crypto/tls"
	"encoding/base64"

	"wayfinder/internal/remote/trustprep"
)

// PairSubprotocol has no read or maintenance capabilities, even after a
// signature. Only the separate trusted local panel can approve the code.
const PairSubprotocol = "wayfinder-pair-v1.1"

type pairHello struct {
	ProtocolMajor int    `json:"protocolMajor"`
	ProtocolMinor int    `json:"protocolMinor"`
	Invitation    string `json:"invitation"`
	PublicKey     string `json:"publicKey"`
	Alias         string `json:"alias"`
}

type pairChallenge struct {
	RouterID string          `json:"routerId"`
	Claim    trustprep.Claim `json:"claim"`
}

type pairPending struct {
	Status           string `json:"status"`
	DeviceID         string `json:"deviceId"`
	ConfirmationCode string `json:"confirmationCode"`
}

// EnableIsolatedPairing binds pairing to the selected authority before serving.
func (s *Server) EnableIsolatedPairing(explicit bool, store *trustprep.Store) error {
	if !explicit || !s.sameLabAuthority(store) || s.pair != nil {
		return trustprep.ErrDenied
	}
	s.pair = store
	return nil
}

func (s *Server) pairDevice(ctx context.Context, wire *tls.Conn, p trustprep.Principal) {
	var begin pairHello
	if readFrame(wire, &begin) != nil || begin.ProtocolMajor != 1 || begin.ProtocolMinor != 1 ||
		ctx.Err() != nil || !s.accessBefore(p.Expiry) {
		return
	}
	ch, err := s.pair.BeginPair(begin.Invitation, p, begin.PublicKey, begin.Alias)
	begin.Invitation = ""
	if err != nil || ctx.Err() != nil {
		return
	}
	if writeFrame(wire, pairChallenge{s.RouterID, ch}) != nil {
		return
	}
	var proof Proof
	if readFrame(wire, &proof) != nil || len(proof.Signature) > 112 || ctx.Err() != nil || !s.accessBefore(p.Expiry) {
		return
	}
	sig, err := base64.RawURLEncoding.Strict().DecodeString(proof.Signature)
	if err != nil {
		return
	}
	code, err := s.pair.ProvePair(ch.Ref, p, sig)
	if err != nil || ctx.Err() != nil || !s.accessBefore(p.Expiry) {
		return
	}
	_ = writeFrame(wire, pairPending{"awaitingLocalApproval", ch.DeviceID, code})
	_ = wire.CloseWrite()
}
