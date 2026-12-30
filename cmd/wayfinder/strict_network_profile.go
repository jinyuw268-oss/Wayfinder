package main

import (
	"crypto/x509"
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"errors"
	"net/netip"

	"wayfinder/internal/ports"
	"wayfinder/internal/strictprobe"
	"wayfinder/internal/strictproxy"
)

type localAdditionalDevice struct {
	strictproxy.FixedDevice
	EnableProtectionDrills bool
}

type localNetworkProfile struct {
	AdditionalDevices      []localAdditionalDevice
	UseAtomicLease         bool
	Device                 string
	Node                   string
	TargetID               string
	ExpectedIPv4           netip.Addr
	HTTPS4                 netip.AddrPort
	DNS                    netip.AddrPort
	EnableDNSUDP           bool
	STUN                   netip.AddrPort
	HTTPS6                 netip.AddrPort
	TLSName                string
	Zone                   string
	ExpectedIPv6           netip.Addr
	RootsPEM               string
	PairDoH                netip.AddrPort
	PairDoHServerName      string
	EnableProtectionDrills bool
}

// The measured instance and the independent witness must agree on the
// exact port-53 destination and the optional UDP grant.
func (p localNetworkProfile) pairTargets() strictproxy.PairProbeTargets {
	return strictproxy.PairProbeTargets{
		ID: p.TargetID, HTTPS: p.HTTPS4, STUN: p.STUN, DoH: p.PairDoH, DoHServerName: p.PairDoHServerName,
		DNS: p.DNS, EnableDNSUDP: p.EnableDNSUDP,
	}
}

func parseStrictNetworkProfile(raw string) (localNetworkProfile, strictproxy.LocalRoundAuthority, error) {
	var p localNetworkProfile
	if len(raw) == 0 || len(raw) > 4096 || json.Unmarshal([]byte(raw), &p, json.RejectUnknownMembers(true), json.MatchCaseInsensitiveNames(true), jsonv1.MatchCaseSensitiveDelimiter(true)) != nil {
		return localNetworkProfile{}, nil, errors.New("invalid local fixed network profile")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(p.RootsPEM)) {
		return localNetworkProfile{}, nil, errors.New("local fixed network profile requires explicit trusted TLS roots")
	}
	grants := make([]strictproxy.FixedDevice, len(p.AdditionalDevices))
	for i, device := range p.AdditionalDevices {
		grants[i] = device.FixedDevice
	}
	owner, err := strictproxy.NewLinuxRoundAuthority(strictproxy.FixedLinuxProfile{
		UseAtomicLease: p.UseAtomicLease,
		Device:         p.Device, Node: p.Node,
		Target:  strictprobe.FixedTarget{ID: p.TargetID, Expected: p.ExpectedIPv4},
		Peers:   strictprobe.FixedPeers{HTTPS4: p.HTTPS4, DNS: p.DNS, EnableDNSUDP: p.EnableDNSUDP, STUN: p.STUN, HTTPS6: p.HTTPS6},
		Profile: strictprobe.EndpointProfile{ID: p.TargetID, TLSName: p.TLSName, Zone: p.Zone, STUNPeer: p.STUN, ExpectedIPv6: p.ExpectedIPv6, Roots: roots},
	}, grants...)
	if err != nil {
		return localNetworkProfile{}, nil, err
	}
	return p, owner, nil
}

// Only serve's operator-supplied startup argument may provide this profile.
// It is not loaded from Web settings, backup imports, or request payloads.
func registerStrictNetworkProfile(enable bool, listen, raw string, hub *ports.Hub) error {
	if raw == "" {
		return nil
	}
	if !enable || hub == nil || len(raw) > 4096 {
		return errors.New("a bounded local fixed profile requires explicit network-check opt-in")
	}
	if !strictNetworkListenAllowed(listen) {
		return errors.New("a local fixed profile requires Linux and an exact loopback listener")
	}
	_, owner, err := parseStrictNetworkProfile(raw)
	if err != nil {
		return err
	}
	ports.Provide[strictproxy.LocalRoundAuthority](hub, owner)
	return nil
}
