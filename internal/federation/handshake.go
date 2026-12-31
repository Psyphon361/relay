package federation

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"relay/internal/config"
)

const (
	pairingSecretDigits = 6
	pairingCheckDigits  = 4
	maxHelloBody        = 4 << 10
)

var (
	// ErrPeerOutdated means the address answered TLS with plain HTTP.
	ErrPeerOutdated = errors.New("peer does not support secure connections")
	// ErrCertificateChanged means the peer is not using the remembered certificate.
	ErrCertificateChanged = errors.New("peer certificate changed")
	// ErrPeerRefused means the peer no longer accepts this device.
	ErrPeerRefused = errors.New("peer refused this device")
	// ErrCodeMismatch means the pairing code belongs to another certificate.
	ErrCodeMismatch = errors.New("pairing code does not match this peer")
)

// HelloRequest asks a sharer to prove that it knows the pairing token.
type HelloRequest struct {
	PeerID string `json:"peerId"`
	Nonce  string `json:"nonce"`
}

// HelloResponse carries the proof and the local address it covers.
type HelloResponse struct {
	Address string `json:"address"`
	Proof   string `json:"proof"`
}

// ProofInput is everything a proof covers. The certificate hashes tie it to one
// TLS connection between two devices, and the nonce to one request.
type ProofInput struct {
	ViewerID, SharerID     string
	Nonce                  string
	SharerCert, ViewerCert string
	Address                string
}

// Proof authenticates input with the decoded pairing token. Every field is
// length-prefixed so that no two inputs share an encoding.
func Proof(token []byte, input ProofInput) string {
	mac := hmac.New(sha256.New, token)
	for _, field := range []string{"relay-peer-proof-v1", input.ViewerID, input.SharerID, input.Nonce, input.SharerCert, input.ViewerCert, input.Address} {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(field)))
		mac.Write(size[:])
		io.WriteString(mac, field)
	}
	return hex.EncodeToString(mac.Sum(nil))
}

// DecodeToken returns the key bytes of a pairing token.
func DecodeToken(token string) ([]byte, bool) {
	key, err := hex.DecodeString(token)
	return key, err == nil && len(key) == 32
}

// PairingCheck is the last part of a pairing code. It lets the viewer notice an
// impostor's certificate before sending the secret part.
func PairingCheck(secret, certHash string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	io.WriteString(mac, "relay-pairing-check-v1")
	io.WriteString(mac, certHash)
	return fmt.Sprintf("%0*d", pairingCheckDigits, binary.BigEndian.Uint64(mac.Sum(nil))%10000)
}

func splitPairingCode(code string) (secret, check string, ok bool) {
	if len(code) != pairingSecretDigits+pairingCheckDigits || strings.Trim(code, "0123456789") != "" {
		return "", "", false
	}
	return code[:pairingSecretDigits], code[pairingSecretDigits:], true
}

// secureClient derives a TLS client that accepts a certificate only if check
// does. Connections are not reused: each request must pass its own check, and a
// pooled connection could have passed another peer's.
func secureClient(client *http.Client, identity *Identity, check func(certHash string) error) (*http.Client, error) {
	base, ok := client.Transport.(*http.Transport)
	if !ok || identity == nil {
		return nil, errors.New("peer client cannot use TLS")
	}
	transport := base.Clone()
	transport.DisableKeepAlives = true
	transport.TLSClientConfig = &tls.Config{
		Certificates: []tls.Certificate{identity.Certificate},
		MinVersion:   tls.VersionTLS13,
		// Peers have self-signed certificates; VerifyConnection decides instead.
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			return check(CertHash(state.PeerCertificates[0].Raw))
		},
	}
	secure := *client
	secure.Transport = transport
	return &secure, nil
}

// secureURL addresses the peer API over TLS on the peer's normal port.
func secureURL(baseURL, path string) (string, error) {
	base, err := ValidatePeerBaseURL(baseURL)
	if err != nil {
		return "", err
	}
	if base.Port() == "" && base.Scheme == "http" {
		base.Host = net.JoinHostPort(base.Hostname(), "80")
	}
	return (&url.URL{Scheme: "https", Host: base.Host, Path: path}).String(), nil
}

// VerifiedPeer is what a peer proved about itself.
type VerifiedPeer struct {
	CertHash string
	// Address is the peer's own end of the connection. It differs from the
	// dialed address when something forwards the traffic.
	Address netip.AddrPort
}

// VerifyPeer checks that the peer at its base URL knows the pairing token and
// owns the certificate it presents. The token itself is not sent.
func VerifyPeer(ctx context.Context, client *http.Client, identity *Identity, peer config.PeerConfig, localID string) (VerifiedPeer, error) {
	key, ok := DecodeToken(peer.Token)
	if !ok {
		return VerifiedPeer{}, errors.New("invalid peer token")
	}
	var seen string
	secure, err := secureClient(client, identity, func(certHash string) error {
		if peer.CertHash != "" && certHash != peer.CertHash {
			return ErrCertificateChanged
		}
		seen = certHash
		return nil
	})
	if err != nil {
		return VerifiedPeer{}, err
	}
	var random [32]byte
	rand.Read(random[:])
	nonce := hex.EncodeToString(random[:])
	endpoint, err := secureURL(peer.BaseURL, "/api/v1/peer/hello")
	if err != nil {
		return VerifiedPeer{}, err
	}
	var response HelloResponse
	if err := postJSON(ctx, secure, endpoint, HelloRequest{PeerID: localID, Nonce: nonce}, maxHelloBody, &response); err != nil {
		return VerifiedPeer{}, err
	}
	want := Proof(key, ProofInput{ViewerID: localID, SharerID: peer.ID, Nonce: nonce,
		SharerCert: seen, ViewerCert: identity.Hash, Address: response.Address})
	if !hmac.Equal([]byte(response.Proof), []byte(want)) {
		return VerifiedPeer{}, ErrPeerRefused
	}
	address, err := netip.ParseAddrPort(response.Address)
	if err != nil {
		return VerifiedPeer{}, errors.New("invalid peer address")
	}
	return VerifiedPeer{CertHash: seen, Address: netip.AddrPortFrom(address.Addr().Unmap(), address.Port())}, nil
}

func postJSON(ctx context.Context, client *http.Client, endpoint string, body any, limit int64, dest any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return errors.New("encode peer request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return errors.New("invalid peer request")
	}
	req.Header.Set("Content-Type", "application/json")
	return requestJSON(client, req, limit, dest)
}
