package server

import (
	"context"
	"errors"
	"slices"
	"time"

	"relay/internal/config"
	"relay/internal/federation"
)

const (
	recoveryMinDelay = 5 * time.Second
	recoveryMaxDelay = 5 * time.Minute
	recoveryTimeout  = 30 * time.Second
)

// recoveryBackoff spaces out searches for a peer that stays offline.
type recoveryBackoff struct {
	delay time.Duration
	next  time.Time
}

// confirmPeer checks that a peer answers at baseURL and saves that address and
// its certificate. Nothing is saved if the peer was removed, paired again or
// moved in the meantime. A direct address must be the peer's own.
func (s *Server) confirmPeer(ctx context.Context, peer config.PeerConfig, baseURL string, direct bool) (config.PeerConfig, error) {
	target := peer
	target.BaseURL = baseURL
	verified, err := federation.VerifyPeer(ctx, s.PeerClient, s.identity, target, s.configSnapshot().NodeID)
	if err != nil {
		return peer, err
	}
	if direct && baseURL != "http://"+verified.Address.String() {
		return peer, errors.New("peer was reached through another device")
	}
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	if err := ctx.Err(); err != nil {
		return peer, err
	}
	next := cloneConfig(s.configSnapshot())
	i := slices.IndexFunc(next.Peers, func(p config.PeerConfig) bool { return samePeer(p, peer) })
	if i < 0 {
		return peer, errors.New("peer changed during verification")
	}
	// Another request may have remembered a certificate first.
	if saved := next.Peers[i].CertHash; saved != "" && saved != verified.CertHash {
		return peer, federation.ErrCertificateChanged
	}
	target.Name, target.CertHash = next.Peers[i].Name, verified.CertHash
	if next.Peers[i] != target {
		next.Peers[i] = target
		if err := s.commitConfig(next, false, false); err != nil {
			return peer, err
		}
	}
	return target, nil
}

// peerFound runs without locks after confirmPeer has saved a new address.
func (s *Server) peerFound(peer config.PeerConfig) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if !containsPeer(s.cfg.Peers, peer) {
		return
	}
	s.peerOnline[peer.ID] = true
	s.setPeerProblem(peer, nil)
	delete(s.recovery, peer.ID)
}

// recoverPeer runs with cfgMu held, after a peer failed to answer at its saved
// address. It looks for the peer elsewhere on the network in the background.
func (s *Server) recoverPeer(peer config.PeerConfig) {
	if s.Discover == nil || s.peerRecovering[peer.ID] || time.Now().Before(s.recovery[peer.ID].next) {
		return
	}
	started := s.goBackground(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, recoveryTimeout)
		defer cancel()
		found := s.findPeer(ctx, peer)
		s.cfgMu.Lock()
		defer s.cfgMu.Unlock()
		delete(s.peerRecovering, peer.ID)
		if !found && containsPeer(s.cfg.Peers, peer) {
			delay := min(max(2*s.recovery[peer.ID].delay, recoveryMinDelay), recoveryMaxDelay)
			s.recovery[peer.ID] = recoveryBackoff{delay: delay, next: time.Now().Add(delay)}
		}
	})
	if started {
		s.peerRecovering[peer.ID] = true
	}
}

func (s *Server) findPeer(ctx context.Context, peer config.PeerConfig) bool {
	for _, address := range federation.RecoveryCandidates(s.Discover(ctx), peer.ID) {
		baseURL := "http://" + address.String()
		if baseURL == peer.BaseURL {
			continue
		}
		if moved, err := s.confirmPeer(ctx, peer, baseURL, true); err == nil {
			s.peerFound(moved)
			return true
		}
	}
	return false
}

// RetryPeers looks for offline peers right away. Call it when the network
// changes or the computer wakes from sleep.
func (s *Server) RetryPeers() {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	clear(s.recovery)
	for _, peer := range s.cfg.Peers {
		if online, known := s.peerOnline[peer.ID]; known && !online {
			s.probePeer(peer)
		}
	}
}
