package federation

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

// Identity is this host's certificate. Paired devices remember its hash, so
// losing or replacing it means pairing again.
type Identity struct {
	Certificate tls.Certificate
	Hash        string
}

// CertHash identifies a certificate by the SHA-256 of its DER encoding.
func CertHash(der []byte) string {
	hash := sha256.Sum256(der)
	return hex.EncodeToString(hash[:])
}

// LoadOrCreateIdentity reads the certificate and key at path, creating them on
// first use. An unreadable or damaged file is an error and is left untouched.
func LoadOrCreateIdentity(path string) (*Identity, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return createIdentity(path)
	}
	if err != nil {
		return nil, fmt.Errorf("read host identity: %w", err)
	}
	identity, err := parseIdentity(data)
	if err != nil {
		return nil, fmt.Errorf("host identity %q is damaged (restore it, or delete it and pair devices again): %w", path, err)
	}
	return identity, nil
}

func parseIdentity(data []byte) (*Identity, error) {
	cert, err := tls.X509KeyPair(data, data)
	if err != nil {
		return nil, err
	}
	return &Identity{Certificate: cert, Hash: CertHash(cert.Certificate[0])}, nil
}

func createIdentity(path string) (*Identity, error) {
	data, err := newIdentityPEM()
	if err != nil {
		return nil, err
	}
	identity, err := parseIdentity(data)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	// CreateTemp makes the file 0600. Publishing a complete file means a crash
	// cannot leave a damaged identity behind.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".relay-identity-*.pem")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(data); err != nil {
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	// Unlike renaming, linking fails if another Relay starting at the same time
	// was faster. Its identity is the one to use.
	err = os.Link(tmp.Name(), path)
	if errors.Is(err, fs.ErrExist) {
		return LoadOrCreateIdentity(path)
	}
	if err != nil {
		// ponytail: file systems without hard links, such as exFAT, lack that guard.
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		return nil, err
	}
	return identity, nil
}

func newIdentityPEM() ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, err
	}
	// Devices compare the hash, never the dates, so the certificate must not
	// depend on this computer's clock.
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Relay"},
		NotBefore:    time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:     time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	for _, block := range []*pem.Block{{Type: "CERTIFICATE", Bytes: der}, {Type: "PRIVATE KEY", Bytes: keyDER}} {
		if err := pem.Encode(&out, block); err != nil {
			return nil, err
		}
	}
	return out.Bytes(), nil
}

// ServerTLSConfig is for requests from paired devices. Client certificates are
// requested but checked by the handlers, because older devices have none.
func (i *Identity) ServerTLSConfig() *tls.Config {
	return &tls.Config{
		Certificates:           []tls.Certificate{i.Certificate},
		MinVersion:             tls.VersionTLS13,
		ClientAuth:             tls.RequestClientCert,
		SessionTicketsDisabled: true,
		NextProtos:             []string{"http/1.1"},
	}
}
