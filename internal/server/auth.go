package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const sessionCookie = "relay_session"
const sessionLifetime = 24 * time.Hour
const maxSessions = 128
const streamLifetime = 6 * time.Hour
const linkRounding = 30 * time.Minute

func randomToken() string {
	var data [32]byte
	rand.Read(data[:])
	return base64.RawURLEncoding.EncodeToString(data[:])
}

func (s *Server) authenticated(r *http.Request) bool {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	if s.cfg.PIN == "" {
		return true
	}
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	s.authMu.Lock()
	defer s.authMu.Unlock()
	created, ok := s.sessions[cookie.Value]
	if !ok {
		return false
	}
	if !created.Add(sessionLifetime).After(time.Now()) {
		delete(s.sessions, cookie.Value)
		return false
	}
	return true
}

func remoteIP(remote string) string {
	ip, _, err := net.SplitHostPort(remote)
	if err != nil {
		return remote
	}
	return ip
}

func (s *Server) allowAttempt(ip string, now time.Time) bool {
	return s.allowAttempts(ip, 5, now)
}

// allowAttempts counts one attempt for key unless it has reached limit in the
// last minute.
func (s *Server) allowAttempts(key string, limit int, now time.Time) bool {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	cutoff := now.Add(-time.Minute)
	for id, attempts := range s.attempts {
		for len(attempts) > 0 && !attempts[0].After(cutoff) {
			attempts = attempts[1:]
		}
		if len(attempts) == 0 {
			delete(s.attempts, id)
		} else {
			s.attempts[id] = attempts
		}
	}
	if len(s.attempts[key]) >= limit {
		return false
	}
	s.attempts[key] = append(s.attempts[key], now)
	return true
}

func (s *Server) releaseAttempt(ip string, now time.Time) {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	attempts := s.attempts[ip]
	for i, attempted := range attempts {
		if attempted == now {
			s.attempts[ip] = append(attempts[:i], attempts[i+1:]...)
			return
		}
	}
}

func (s *Server) handleAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.configSnapshot().PIN != "" {
		ip, now := remoteIP(r.RemoteAddr), time.Now()
		if !s.allowAttempt(ip, now) {
			w.Header().Set("Retry-After", "60")
			writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "rate_limited", "retryAfterSec": 60})
			return
		}
		var body struct {
			PIN string `json:"pin"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
			apiError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		s.cfgMu.RLock()
		if s.cfg.PIN == "" {
			s.cfgMu.RUnlock()
			writeJSON(w, http.StatusOK, map[string]bool{"authenticated": true})
			return
		}
		got, want := sha256.Sum256([]byte(body.PIN)), sha256.Sum256([]byte(s.cfg.PIN))
		if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			s.cfgMu.RUnlock()
			apiError(w, http.StatusUnauthorized, "invalid_pin")
			return
		}
		s.releaseAttempt(ip, now)
		token := randomToken()
		s.authMu.Lock()
		if old, err := r.Cookie(sessionCookie); err == nil {
			delete(s.sessions, old.Value)
		}
		created := time.Now()
		var oldestToken string
		var oldest time.Time
		for token, issued := range s.sessions {
			if !issued.Add(sessionLifetime).After(created) {
				delete(s.sessions, token)
			} else if oldestToken == "" || issued.Before(oldest) {
				oldestToken, oldest = token, issued
			}
		}
		if len(s.sessions) >= maxSessions {
			delete(s.sessions, oldestToken)
		}
		s.sessions[token] = created
		s.authMu.Unlock()
		s.cfgMu.RUnlock()
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil})
	}
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		s.authMu.Lock()
		delete(s.sessions, cookie.Value)
		s.authMu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": false})
}

func (s *Server) signature(rootID, rel string, expiry int64) string {
	return s.operationSignature("stream", rootID, rel, expiry)
}

func (s *Server) operationSignature(op, rootID, rel string, expiry int64) string {
	s.cfgMu.RLock()
	secret, nodeID := s.secret, s.cfg.NodeID
	s.cfgMu.RUnlock()
	mac := hmac.New(sha256.New, secret[:])
	// JSON escaping gives each field an unambiguous representation.
	_ = json.NewEncoder(mac).Encode([]string{nodeID, rootID, rel, op, strconv.FormatInt(expiry, 10)})
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) signedURL(stream, rootID, rel string, expiry int64) string {
	return fmt.Sprintf("%s?t=%s&exp=%d", stream, s.signature(rootID, rel, expiry), expiry)
}

func (s *Server) validStreamToken(r *http.Request, rootID, rel string) bool {
	op := "stream"
	if r.URL.Query().Get("download") == "1" {
		op = "download"
	}
	return s.validToken(r, op, rootID, rel)
}

func (s *Server) validToken(r *http.Request, op, rootID, rel string) bool {
	query := r.URL.Query()
	expiry, err := strconv.ParseInt(query.Get("exp"), 10, 64)
	now := time.Now().Unix()
	if err != nil || expiry <= now || expiry > now+int64(streamLifetime/time.Second) {
		return false
	}
	return hmac.Equal([]byte(query.Get("t")), []byte(s.operationSignature(op, rootID, rel, expiry)))
}

func (s *Server) authorizeMedia(w http.ResponseWriter, r *http.Request, op, rootID, rel string) bool {
	signed := s.validToken(r, op, rootID, rel)
	if !signed && !s.authenticated(r) {
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return false
	}
	if signed {
		w.Header().Set("Cache-Control", "private, no-store")
		if op == "stream" || op == "download" || op == "thumb" || op == "subtitles" {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
	}
	return true
}

// RedactURL returns a log-safe URL without revealing a stream token.
func RedactURL(u *url.URL) string {
	if u == nil {
		return ""
	}
	copyURL := *u
	query, err := url.ParseQuery(copyURL.RawQuery)
	if err != nil {
		copyURL.RawQuery = "REDACTED"
		return copyURL.String()
	}
	if query.Has("t") {
		query.Set("t", "REDACTED")
		copyURL.RawQuery = query.Encode()
	}
	return copyURL.String()
}
