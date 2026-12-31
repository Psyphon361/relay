// Package federation manages pairing, discovery, and requests to Relay peers.
package federation

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/mdns"

	"relay/internal/config"
)

const (
	pairingExpiry      = 5 * time.Minute
	maxPairingFailures = 5
	maxPairBody        = 64 << 10
	maxLibraryBody     = 16 << 20
	libraryTimeout     = 2500 * time.Millisecond
)

// PairingManager holds a single active pairing code and its global failure count.
// Its zero value is ready to use.
type PairingManager struct {
	mu        sync.Mutex
	codeHash  [sha256.Size]byte
	expiresAt time.Time
	failures  int
}

func (m *PairingManager) GenerateCode() (string, time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	number, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", time.Time{}, err
	}
	code := fmt.Sprintf("%06d", number.Int64())
	m.codeHash = sha256.Sum256([]byte(code))
	m.expiresAt = time.Now().Add(pairingExpiry)
	m.failures = 0
	return code, m.expiresAt, nil
}

func (m *PairingManager) VerifyAndConsume(code string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !time.Now().Before(m.expiresAt) {
		m.clearCode()
		return false, nil
	}
	hash := sha256.Sum256([]byte(code))
	if subtle.ConstantTimeCompare(hash[:], m.codeHash[:]) == 1 {
		m.clearCode()
		return true, nil
	}
	m.failures++
	if m.failures >= maxPairingFailures {
		m.clearCode()
	}
	return false, nil
}

// clearCode runs with the pairing manager lock held.
func (m *PairingManager) clearCode() {
	m.codeHash = [sha256.Size]byte{}
	m.expiresAt = time.Time{}
}

// ValidatePeerBaseURL accepts HTTP(S) origins only and removes trailing slashes.
func ValidatePeerBaseURL(baseURL string) (*url.URL, error) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || strings.Contains(baseURL, "#") || strings.Trim(u.EscapedPath(), "/") != "" ||
		strings.ContainsAny(u.Host, "\\%") {
		return nil, errors.New("invalid peer base URL")
	}
	if strings.HasPrefix(u.Host, "[") {
		ip, err := netip.ParseAddr(u.Hostname())
		if err != nil || !ip.Is6() {
			return nil, errors.New("invalid peer host")
		}
	} else if strings.ContainsAny(u.Host, "[]") || strings.Count(u.Host, ":") > 1 {
		return nil, errors.New("invalid peer host")
	}
	if strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("invalid peer port")
	}
	if port := u.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return nil, errors.New("invalid peer port")
		}
	}
	u.Path, u.RawPath = "", ""
	return u, nil
}

// NormalizePeerAddress checks an address typed by the user. Relay does not serve
// media over TLS, so an https address would pair but never play anything.
func NormalizePeerAddress(address string) (string, error) {
	u, err := ValidatePeerBaseURL(address)
	if err != nil {
		return "", err
	}
	if u.Scheme != "http" {
		return "", errors.New("peer address must start with http://")
	}
	return u.String(), nil
}

func allowedPeerIP(ip netip.Addr, allowLoopback bool) bool {
	ip = ip.Unmap()
	// EC2's IPv6 instance metadata endpoint is within the ULA range.
	if ip == netip.MustParseAddr("fd00:ec2::254") {
		return false
	}
	return ip.IsPrivate() || (allowLoopback && ip.IsLoopback())
}

// NewPeerHTTPClient uses direct connections to private addresses discovered by
// DNS, so a later name lookup cannot redirect a connection to a public address.
func NewPeerHTTPClient(timeout time.Duration, allowLoopback bool) *http.Client {
	dialer := &net.Dialer{Timeout: timeout}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, errors.New("invalid peer address")
			}
			addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return nil, errors.New("peer host resolution failed")
			}
			for _, ip := range addresses {
				if !allowedPeerIP(ip, allowLoopback) {
					continue
				}
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
				if err == nil {
					return conn, nil
				}
			}
			return nil, errors.New("no accessible private peer address")
		},
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

type DiscoveredPeer struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	BaseURL string `json:"baseUrl"`
}

// DiscoverPeers browses Relay's mDNS service and ignores unavailable interfaces.
func DiscoverPeers(ctx context.Context, localID string, timeout time.Duration) []DiscoveredPeer {
	empty := []DiscoveredPeer{}
	if ctx.Err() != nil || timeout <= 0 {
		return empty
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	entries := make(chan *mdns.ServiceEntry, 64)
	params := mdns.DefaultParams("_relay._tcp")
	params.Entries = entries
	params.Timeout = timeout
	if deadline, ok := ctx.Deadline(); ok {
		params.Timeout = min(timeout, time.Until(deadline))
		if params.Timeout <= 0 {
			return empty
		}
	}
	params.Logger = log.New(io.Discard, "", 0)
	go func() {
		_ = mdns.QueryContext(ctx, params)
		close(entries)
	}()

	// Entries remain mutable until the mDNS query finishes.
	var collected []*mdns.ServiceEntry
	for {
		select {
		case entry, ok := <-entries:
			if !ok {
				return parseDiscoveredPeers(collected, localID)
			}
			collected = append(collected, entry)
		case <-ctx.Done():
			// QueryContext closes its sockets, but may run until its timeout.
			// Drain any remaining entries without accessing their mutable fields.
			go func() {
				for range entries {
				}
			}()
			return empty
		}
	}
}

func parseDiscoveredPeers(entries []*mdns.ServiceEntry, localID string) []DiscoveredPeer {
	peers := []DiscoveredPeer{}
	seen := make(map[string]bool)
	for _, entry := range entries {
		if entry == nil || entry.Port < 1 || entry.Port > 65535 {
			continue
		}
		var id, name string
		for _, field := range entry.InfoFields {
			key, value, _ := strings.Cut(field, "=")
			switch key {
			case "id":
				id = value
			case "name":
				name = value
			}
		}
		if strings.TrimSpace(id) == "" || id == localID || seen[id] || strings.TrimSpace(name) == "" {
			continue
		}
		for _, ip := range []net.IP{entry.AddrV4, entry.AddrV6, entry.Addr} {
			addr, valid := netip.AddrFromSlice(ip)
			if !valid || !allowedPeerIP(addr, false) {
				continue
			}
			peers = append(peers, DiscoveredPeer{
				ID: id, Name: name,
				BaseURL: "http://" + net.JoinHostPort(addr.Unmap().String(), strconv.Itoa(entry.Port)),
			})
			seen[id] = true
			break
		}
	}
	return peers
}

func isPeerMediaPath(path string) bool {
	return strings.HasPrefix(path, "/api/v1/stream/") ||
		strings.HasPrefix(path, "/api/v1/thumb/") ||
		strings.HasPrefix(path, "/api/v1/subtitles/") ||
		path == "/api/v1/zip"
}

// PinPeerURL binds a media API path and its query to a validated peer origin.
func PinPeerURL(baseURL, rawPath string) (string, error) {
	base, err := ValidatePeerBaseURL(baseURL)
	if err != nil {
		return "", err
	}
	requestPath, _, _ := strings.Cut(rawPath, "?")
	u, err := url.Parse(rawPath)
	if err != nil || u.IsAbs() || u.Host != "" || u.User != nil ||
		u.Fragment != "" || strings.Contains(rawPath, "#") ||
		!isPeerMediaPath(requestPath) {
		return "", errors.New("invalid peer API path")
	}
	if _, err := url.QueryUnescape(u.RawQuery); err != nil {
		return "", errors.New("invalid peer API query")
	}
	// Check the decoded path for traversal and Windows separators. Reject
	// nested escaping that could conceal traversal from an additional decoder.
	path := u.Path
	for {
		if !isPeerMediaPath(path) || strings.ContainsAny(path, "\\") || strings.ContainsFunc(path, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return "", errors.New("invalid peer API path")
		}
		for _, component := range strings.Split(path, "/") {
			if component == "." || component == ".." {
				return "", errors.New("invalid peer API path")
			}
		}
		decoded, err := url.PathUnescape(path)
		if err != nil {
			return "", errors.New("invalid peer API path")
		}
		if decoded == path {
			break
		}
		path = decoded
	}
	u.Scheme, u.Host = base.Scheme, base.Host
	return u.String(), nil
}

// PairWithPeer exchanges a pairing code for the peer's bearer token. The secret
// part is sent only to the certificate that the rest of the code belongs to.
func PairWithPeer(ctx context.Context, client *http.Client, identity *Identity, baseURL, code, localID, localName string) (config.PeerConfig, error) {
	baseURL, err := NormalizePeerAddress(baseURL)
	if err != nil {
		return config.PeerConfig{}, err
	}
	secret, check, ok := splitPairingCode(code)
	if !ok {
		return config.PeerConfig{}, ErrCodeMismatch
	}
	var seen string
	secure, err := secureClient(client, identity, func(certHash string) error {
		if subtle.ConstantTimeCompare([]byte(PairingCheck(secret, certHash)), []byte(check)) != 1 {
			return ErrCodeMismatch
		}
		seen = certHash
		return nil
	})
	if err != nil {
		return config.PeerConfig{}, err
	}
	endpoint, err := secureURL(baseURL, "/api/v1/peer/pair")
	if err != nil {
		return config.PeerConfig{}, err
	}
	var response struct {
		NodeID   string `json:"nodeId"`
		NodeName string `json:"nodeName"`
		Token    string `json:"token"`
	}
	payload := map[string]string{"code": secret, "peerId": localID, "peerName": localName}
	if err := postJSON(ctx, secure, endpoint, payload, maxPairBody, &response); err != nil {
		return config.PeerConfig{}, err
	}
	if _, ok := DecodeToken(response.Token); !ok || strings.TrimSpace(response.NodeID) == "" ||
		response.NodeID == localID || strings.TrimSpace(response.NodeName) == "" {
		return config.PeerConfig{}, errors.New("invalid pairing response")
	}
	return config.PeerConfig{ID: response.NodeID, Name: response.NodeName, BaseURL: baseURL, Token: response.Token, CertHash: seen}, nil
}

// FetchPeerLibrary retrieves a snapshot from a paired Relay. The token is sent
// only to the remembered certificate.
func FetchPeerLibrary(ctx context.Context, client *http.Client, identity *Identity, peer config.PeerConfig, dest any) error {
	if peer.CertHash == "" {
		return errors.New("peer certificate is not verified")
	}
	ctx, cancel := context.WithTimeout(ctx, libraryTimeout)
	defer cancel()
	secure, err := secureClient(client, identity, func(certHash string) error {
		if certHash != peer.CertHash {
			return ErrCertificateChanged
		}
		return nil
	})
	if err != nil {
		return err
	}
	endpoint, err := secureURL(peer.BaseURL, "/api/v1/peer/library")
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return errors.New("invalid peer library request")
	}
	req.Header.Set("Authorization", "Bearer "+peer.Token)
	return requestJSON(secure, req, maxLibraryBody, dest)
}

func requestJSON(client *http.Client, req *http.Request, limit int64, dest any) error {
	resp, err := client.Do(req)
	if err != nil {
		for _, known := range []error{ErrCertificateChanged, ErrCodeMismatch} {
			if errors.Is(err, known) {
				return known
			}
		}
		if errors.Is(err, http.ErrSchemeMismatch) {
			return ErrPeerOutdated
		}
		return errors.New("peer request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return ErrPeerRefused
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("peer returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return errors.New("read peer response failed")
	}
	if int64(len(body)) > limit {
		return errors.New("peer response too large")
	}
	if err := json.Unmarshal(body, dest); err != nil {
		return errors.New("invalid peer JSON response")
	}
	return nil
}
