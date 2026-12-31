package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"relay/internal/config"
	"relay/internal/network"
)

const movedAddress = "192.168.1.77:9090"

func announcement(address string) network.Announcement {
	parsed := netip.MustParseAddrPort(address)
	return network.Announcement{ID: "sharer", Sender: parsed.Addr(), Addrs: []netip.AddrPort{parsed}}
}

func announcing(addresses ...string) func(context.Context) []network.Announcement {
	var found []network.Announcement
	for _, address := range addresses {
		found = append(found, announcement(address))
	}
	return func(context.Context) []network.Announcement { return found }
}

// newConnectedPair returns a pair that has talked to each other before.
func newConnectedPair(t *testing.T) (viewer, sharer *Server, lan *fakeLAN) {
	t.Helper()
	viewer, sharer, lan = newExistingPairing(t)
	lan.serve(t, sharerAddress, sharer.identity, sharer.Handler())
	if peer := peerState(t, viewer); !peer.Online {
		t.Fatalf("pair is not connected: %+v", peer)
	}
	return viewer, sharer, lan
}

func savedPeer(t *testing.T, s *Server) config.PeerConfig {
	t.Helper()
	stored, err := config.LoadOrInit(s.ConfigPath)
	if err != nil || len(stored.Peers) != 1 {
		t.Fatalf("stored peers: %v", err)
	}
	return stored.Peers[0]
}

func TestPeerIsFoundAtNewAddress(t *testing.T) {
	for name, address := range map[string]string{"IP": "192.168.1.77:8080", "port": "192.168.1.50:9090"} {
		t.Run(name, func(t *testing.T) {
			viewer, sharer, lan := newConnectedPair(t)
			before := savedPeer(t, viewer)
			lan.remove(sharerAddress)
			lan.serve(t, address, sharer.identity, sharer.Handler())
			viewer.Discover = announcing(address)
			peerState(t, viewer)
			viewer.probes.Wait()
			after := savedPeer(t, viewer)
			if after.BaseURL != "http://"+address || after.Token != before.Token || after.CertHash != before.CertHash {
				t.Fatal("new address was not saved, or the pairing changed")
			}
			peer := peerState(t, viewer)
			if !peer.Online || peer.BaseURL != "http://"+address || peer.Problem != "" {
				t.Fatalf("after recovery: %+v", peer)
			}
		})
	}
}

func TestPeerPairedBeforeCertificatesIsFound(t *testing.T) {
	viewer, sharer, lan := newExistingPairing(t)
	lan.serve(t, movedAddress, sharer.identity, sharer.Handler())
	viewer.Discover = announcing(movedAddress)
	peerState(t, viewer)
	viewer.probes.Wait()
	if peer := savedPeer(t, viewer); peer.BaseURL != "http://"+movedAddress || peer.CertHash != sharer.identity.Hash {
		t.Fatalf("saved address %s", peer.BaseURL)
	}
}

func TestRecoverySkipsImpostors(t *testing.T) {
	viewer, sharer, lan := newConnectedPair(t)
	lan.remove(sharerAddress)
	var requests atomic.Int32
	count := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) })
	// Impostors with the right ID answer first, and one of them took over the
	// old address.
	impostors := []string{"192.168.1.60:8080", "192.168.1.61:8080", sharerAddress}
	for _, address := range impostors {
		lan.serve(t, address, newTestIdentity(t), count)
	}
	lan.serve(t, movedAddress, sharer.identity, sharer.Handler())
	viewer.Discover = announcing(append(impostors, movedAddress)...)
	peerState(t, viewer)
	viewer.probes.Wait()
	if peer := peerState(t, viewer); !peer.Online || peer.BaseURL != "http://"+movedAddress || peer.Problem != "" {
		t.Fatalf("after recovery: %+v", peer)
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("impostors received %d requests", got)
	}
}

func TestRecoveryRejectsForwarders(t *testing.T) {
	viewer, sharer, lan := newConnectedPair(t)
	lan.remove(sharerAddress)
	// The forwarder reaches the real sharer, so only the address gives it away.
	lan.serve(t, movedAddress, sharer.identity, sharer.Handler())
	lan.forward(t, "192.168.1.60:8080", movedAddress)
	viewer.Discover = announcing("192.168.1.60:8080")
	peerState(t, viewer)
	viewer.probes.Wait()
	if lan.dialCount("192.168.1.60:8080") == 0 {
		t.Fatal("forwarder was not tried")
	}
	if peer := savedPeer(t, viewer); peer.BaseURL != sharerURL {
		t.Fatalf("forwarder saved as %s", peer.BaseURL)
	}
}

func TestPeerChangedDuringRecovery(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *Server){
		"removed": func(t *testing.T, viewer *Server) {
			if w := loopbackRequest(viewer, "DELETE", "/api/v1/admin/peers/sharer", nil); w.Code != 200 {
				t.Errorf("remove: %d", w.Code)
			}
		},
		"paired again": func(t *testing.T, viewer *Server) {
			viewer.mutationMu.Lock()
			defer viewer.mutationMu.Unlock()
			next := cloneConfig(viewer.configSnapshot())
			next.Peers[0].Token = oldToken[:62] + "00"
			if err := viewer.commitConfig(next, false, false); err != nil {
				t.Error(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			viewer, sharer, lan := newConnectedPair(t)
			lan.remove(sharerAddress)
			var changed []config.PeerConfig
			// The change lands after the sharer was reached and before it is saved.
			lan.serve(t, movedAddress, sharer.identity, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if changed == nil {
					change(t, viewer)
					changed = append([]config.PeerConfig{}, viewer.configSnapshot().Peers...)
				}
				sharer.Handler().ServeHTTP(w, r)
			}))
			viewer.Discover = announcing(movedAddress)
			viewer.forgetOfflinePeers()
			request(viewer, "GET", "/api/v1/library", nil, nil)
			viewer.probes.Wait()
			if changed == nil {
				t.Fatal("recovery did not reach the sharer")
			}
			got := viewer.configSnapshot().Peers
			if len(got) != len(changed) || len(got) == 1 && got[0] != changed[0] {
				t.Fatalf("recovery overwrote the change: %d peers", len(got))
			}
		})
	}
}

func TestRecoveryBackoffAndWake(t *testing.T) {
	viewer, sharer, lan := newConnectedPair(t)
	lan.remove(sharerAddress)
	var searches int
	viewer.Discover = func(context.Context) []network.Announcement { searches++; return nil }
	load := func() {
		request(viewer, "GET", "/api/v1/library", nil, nil)
		viewer.probes.Wait()
	}
	load()
	load()
	load()
	if searches != 1 {
		t.Fatalf("%d searches within the first delay", searches)
	}
	var delays []time.Duration
	for range 9 {
		state := viewer.recovery["sharer"]
		if wait := time.Until(state.next); wait > state.delay || wait < state.delay-5*time.Second {
			t.Fatalf("next search in %v for delay %v", wait, state.delay)
		}
		delays = append(delays, state.delay)
		viewer.recovery["sharer"] = recoveryBackoff{delay: state.delay}
		load()
	}
	if searches != 10 || delays[0] != 5*time.Second || delays[1] != 10*time.Second || delays[8] != 5*time.Minute {
		t.Fatalf("%d searches with delays %v", searches, delays)
	}

	// A manual refresh searches at once.
	if w := request(viewer, "POST", "/api/v1/library/refresh", nil, nil); w.Code != 200 {
		t.Fatalf("refresh: %d", w.Code)
	}
	if load(); searches != 11 || viewer.recovery["sharer"].delay != 5*time.Second {
		t.Fatalf("%d searches after a refresh", searches)
	}

	// So does waking up, even when nobody has the library open.
	lan.serve(t, movedAddress, sharer.identity, sharer.Handler())
	viewer.Discover = announcing(movedAddress)
	viewer.RetryPeers()
	viewer.probes.Wait()
	if peer := savedPeer(t, viewer); peer.BaseURL != "http://"+movedAddress || !viewer.peerOnline["sharer"] || len(viewer.recovery) != 0 {
		t.Fatalf("after waking up: %s", peer.BaseURL)
	}
	// Peers that are online are left alone.
	before := lan.dialCount(movedAddress)
	viewer.RetryPeers()
	viewer.probes.Wait()
	if lan.dialCount(movedAddress) != before {
		t.Fatal("online peer was probed")
	}
}

func TestChangePeerAddress(t *testing.T) {
	viewer, sharer, lan := newConnectedPair(t)
	lan.remove(sharerAddress)
	lan.serve(t, movedAddress, sharer.identity, sharer.Handler())
	lan.serve(t, "192.168.1.60:8080", newTestIdentity(t), sharer.Handler())
	lan.serve(t, "192.168.1.61:8080", nil, sharer.Handler())
	lan.forward(t, "192.168.1.62:8080", movedAddress)
	change := func(id, address string) *httptest.ResponseRecorder {
		body, err := json.Marshal(map[string]string{"id": id, "baseUrl": address})
		if err != nil {
			t.Fatal(err)
		}
		return loopbackRequest(viewer, "POST", "/api/v1/admin/peers/address", bytes.NewReader(body))
	}
	for _, tc := range []struct {
		id, address, code string
		status            int
	}{
		{"sharer", "http://192.168.1.60:8080", "wrong_device", 400},
		{"sharer", "http://192.168.1.61:8080", "peer_outdated", 400},
		{"sharer", "http://192.168.1.99:8080", "address_failed", 400},
		{"sharer", "https://" + movedAddress, "invalid_address", 400},
		{"sharer", "192.168.1.77", "invalid_address", 400},
		{"other", "http://" + movedAddress, "not_found", 404},
	} {
		if w := change(tc.id, tc.address); w.Code != tc.status || !strings.Contains(w.Body.String(), tc.code) {
			t.Fatalf("%s: %d %s", tc.address, w.Code, w.Body.String())
		}
		if peer := savedPeer(t, viewer); peer.BaseURL != sharerURL {
			t.Fatalf("%s was saved", tc.address)
		}
	}
	// A typed address may be a forwarder; a discovered one may not.
	for _, address := range []string{"http://192.168.1.62:8080", "http://" + movedAddress} {
		result := decodeResponse[struct{ Paired []publicPeer }](t, change("sharer", address+"/"), 200).Paired
		if len(result) != 1 || !result[0].Online || result[0].BaseURL != address || savedPeer(t, viewer).BaseURL != address {
			t.Fatalf("changed address: %+v", result)
		}
		if peer := peerState(t, viewer); !peer.Online {
			t.Fatalf("peer at %s: %+v", address, peer)
		}
	}
}
