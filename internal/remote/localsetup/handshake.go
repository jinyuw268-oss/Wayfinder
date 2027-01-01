package localsetup

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"time"

	"github.com/bytemare/opaque"
)

const ownerIdentity = "wayfinder/openwrt/root/v1"
const leafName = "wayfinder-p0.invalid"

func suite() *opaque.Configuration {
	conf := opaque.DefaultConfiguration()
	conf.Context = []byte(protocol)
	return conf
}

// OPAQUE authenticates this exact, full TLS handshake, not merely a public
// certificate supplied by an untrusted LAN. No early data or resumption.
func bound(tc *tls.Conn) (*opaque.Configuration, error) {
	s := tc.ConnectionState()
	if !s.HandshakeComplete || s.DidResume || s.Version != tls.VersionTLS13 || s.NegotiatedProtocol != protocol {
		return nil, ErrDenied
	}
	ctx, err := s.ExportKeyingMaterial("EXPORTER-Channel-Binding", []byte{}, 32)
	if err != nil {
		return nil, ErrDenied
	}
	cfg := suite()
	cfg.Context = append(append(cfg.Context, 0), ctx...)
	clear(ctx)
	return cfg, nil
}

// The certificate authenticates the candidate key while OPAQUE authenticates
// the administrator and device. Never import a QR-provided root into the OS.
func candidate(raw []byte) (*x509.Certificate, error) {
	cert, err := x509.ParseCertificate(raw)
	if err != nil || !cert.BasicConstraintsValid || cert.IsCA || !bytes.Equal(cert.RawIssuer, cert.RawSubject) ||
		cert.KeyUsage != x509.KeyUsageDigitalSignature || len(cert.ExtKeyUsage) != 1 ||
		cert.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth || len(cert.UnknownExtKeyUsage) != 0 ||
		cert.SignatureAlgorithm != x509.ECDSAWithSHA256 ||
		cert.CheckSignature(cert.SignatureAlgorithm, cert.RawTBSCertificate, cert.Signature) != nil ||
		cert.VerifyHostname(leafName) != nil || time.Now().Before(cert.NotBefore) || !time.Now().Before(cert.NotAfter) {
		return nil, ErrDenied
	}
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil, ErrDenied
	}
	return cert, nil
}

// Complete the registration entirely inside the local privileged authority.
// Neither a remote enrollment RPC nor a password database is exposed. Keep
// only the OPAQUE record for this boot and this account generation.
type Registration struct {
	key    *opaque.ServerKeyMaterial
	client *opaque.ClientRecord
	prefix []byte
	id     [32]byte
}

func Register(leaf, verifier []byte) (*Registration, error) {
	if _, err := candidate(leaf); err != nil {
		return nil, err
	}
	prefix, err := PrefixOf(verifier)
	if err != nil {
		return nil, err
	}
	cfg := suite()
	srv, err := cfg.Server()
	if err != nil {
		return nil, ErrUnavailable
	}
	id := sha256.Sum256(leaf)
	sk, pk := cfg.KeyGen()
	key := &opaque.ServerKeyMaterial{Identity: id[:], PrivateKey: sk, PublicKeyBytes: pk.Encode(), OPRFGlobalSeed: cfg.GenerateOPRFSeed()}
	if srv.SetKeyMaterial(key) != nil {
		return nil, ErrUnavailable
	}
	cl, err := cfg.Client()
	if err != nil {
		return nil, ErrUnavailable
	}
	defer cl.ClearState()
	// RegistrationInit may retain the input until RegistrationFinalize.
	secret := bytes.Clone(verifier)
	defer clear(secret)
	first, err := cl.RegistrationInit(secret)
	if err != nil {
		return nil, ErrUnavailable
	}
	ident := opaque.RandomBytes(64)
	response, err := srv.RegistrationResponse(first, ident, nil)
	if err != nil {
		return nil, ErrUnavailable
	}
	record, export, err := cl.RegistrationFinalize(response, []byte(ownerIdentity), id[:])
	clear(export)
	if err != nil {
		return nil, ErrUnavailable
	}
	return &Registration{key, &opaque.ClientRecord{CredentialIdentifier: ident, ClientIdentity: []byte(ownerIdentity), RegistrationRecord: record}, prefix, id}, nil
}

// Accept is called only on the private local enrollment transport. The
// caller rechecks the account before publishing or using any authority.
func (r *Registration) Accept(conn net.Conn, cert tls.Certificate) (*Channel, error) {
	if r == nil || len(cert.Certificate) != 1 || sha256.Sum256(cert.Certificate[0]) != r.id || conn.SetDeadline(time.Now().Add(handshakeLimit)) != nil {
		return nil, ErrDenied
	}
	header := make([]byte, len(preface))
	if _, err := io.ReadFull(conn, header); err != nil || string(header) != preface || frame(conn, cert.Certificate[0]) != nil {
		return nil, ErrDenied
	}
	tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13, SessionTicketsDisabled: true, NextProtos: []string{protocol}})
	if tc.Handshake() != nil {
		return nil, ErrDenied
	}
	cfg, err := bound(tc)
	if err != nil {
		return nil, ErrDenied
	}
	srv, err := cfg.Server()
	if err != nil || srv.SetKeyMaterial(r.key) != nil || frame(tc, r.prefix) != nil {
		return nil, ErrDenied
	}
	raw, err := readFrame(tc, 1024)
	if err != nil {
		return nil, ErrDenied
	}
	first, err := srv.Deserialize.KE1(raw)
	if err != nil {
		return nil, ErrDenied
	}
	response, out, err := srv.GenerateKE2(first, r.client)
	if err != nil {
		return nil, ErrDenied
	}
	defer clear(out.SessionSecret)
	defer clear(out.ClientMAC)
	if frame(tc, response.Serialize()) != nil {
		return nil, ErrDenied
	}
	raw, err = readFrame(tc, 1024)
	if err != nil {
		return nil, ErrDenied
	}
	proof, err := srv.Deserialize.KE3(raw)
	if err != nil || srv.LoginFinish(proof, out.ClientMAC) != nil {
		return nil, ErrDenied
	}
	return channel(tc, r.id)
}

func Connect(conn net.Conn, password []byte) (*Channel, error) {
	defer clear(password)
	if conn.SetDeadline(time.Now().Add(handshakeLimit)) != nil {
		return nil, ErrUnavailable
	}
	if n, err := io.WriteString(conn, preface); err != nil || n != len(preface) {
		return nil, ErrUnavailable
	}
	raw, err := readFrame(conn, 4096)
	if err != nil {
		return nil, ErrUnavailable
	}
	cert, err := candidate(raw)
	if err != nil {
		return nil, ErrDenied
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	tc := tls.Client(conn, &tls.Config{ServerName: leafName, RootCAs: roots, MinVersion: tls.VersionTLS13, NextProtos: []string{protocol}})
	if tc.Handshake() != nil {
		return nil, ErrDenied
	}
	peers := tc.ConnectionState().PeerCertificates
	if len(peers) != 1 || !bytes.Equal(peers[0].Raw, raw) {
		return nil, ErrDenied
	}
	cfg, err := bound(tc)
	if err != nil {
		return nil, ErrDenied
	}
	prefix, err := readFrame(tc, 64)
	if err != nil {
		return nil, ErrDenied
	}
	secret, err := derive(password, prefix)
	clear(password)
	if err != nil {
		return nil, ErrDenied
	}
	defer clear(secret)
	cl, err := cfg.Client()
	if err != nil {
		return nil, ErrUnavailable
	}
	defer cl.ClearState()
	first, err := cl.GenerateKE1(secret)
	if err != nil || frame(tc, first.Serialize()) != nil {
		return nil, ErrDenied
	}
	b, err := readFrame(tc, 2048)
	if err != nil {
		return nil, ErrDenied
	}
	response, err := cl.Deserialize.KE2(b)
	if err != nil {
		return nil, ErrDenied
	}
	id := sha256.Sum256(raw)
	proof, key, export, err := cl.GenerateKE3(response, []byte(ownerIdentity), id[:])
	clear(key)
	clear(export)
	if err != nil || frame(tc, proof.Serialize()) != nil {
		return nil, ErrDenied
	}
	return channel(tc, id)
}
