package remote

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

const certName = "router-p0-cert.pem"
const keyName = "router-p0-key.pem"

func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

// InitProductIdentity provisions a dedicated pinned identity for the owner.
func InitProductIdentity(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	leaf, key, err := mintOwnerIdentity(time.Now())
	defer clear(key)
	if err != nil {
		return "", err
	}
	if err = writeNew(filepath.Join(dir, certName), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf})); err != nil {
		return "", err
	}
	if err = writeNew(filepath.Join(dir, keyName), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})); err != nil {
		return "", err
	}
	return fingerprint(leaf), nil
}

func mintOwnerIdentity(now time.Time) ([]byte, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	limit := new(big.Int).Lsh(big.NewInt(1), 120)
	serial, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, nil, err
	}
	c := &x509.Certificate{SerialNumber: serial.Add(serial, big.NewInt(1)),
		Subject: pkix.Name{CommonName: "Wayfinder owner"}, NotBefore: now.Add(-time.Minute), NotAfter: now.AddDate(1, 0, 0),
		DNSNames: []string{"wayfinder-p0.invalid"}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true}
	wire, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	priv, err := x509.MarshalPKCS8PrivateKey(key)
	return wire, priv, err
}

func LoadIdentity(dir string) (tls.Certificate, string, error) {
	t, err := tls.LoadX509KeyPair(filepath.Join(dir, certName), filepath.Join(dir, keyName))
	if err != nil {
		return t, "", err
	}
	if len(t.Certificate) != 1 || t.Leaf == nil || t.Leaf.IsCA || t.Leaf.CheckSignature(t.Leaf.SignatureAlgorithm, t.Leaf.RawTBSCertificate, t.Leaf.Signature) != nil {
		return t, "", errors.New("expected local product leaf identity")
	}
	now := time.Now()
	if now.Before(t.Leaf.NotBefore) || !now.Before(t.Leaf.NotAfter) {
		return t, "", errors.New("product leaf identity expired or not yet valid")
	}
	return t, fingerprint(t.Certificate[0]), nil
}
