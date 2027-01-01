package federation

import (
	"math/rand/v2"
	"net/netip"

	"relay/internal/network"
)

const (
	maxCandidates      = 8
	maxCandidatesPerIP = 2
)

// RecoveryCandidates picks the announced addresses worth trying for a peer.
// Announcements prove nothing, so the limits keep one device from crowding out
// the others, and the random order keeps it from always being tried first.
func RecoveryCandidates(announcements []network.Announcement, id string) []netip.AddrPort {
	var found []netip.AddrPort
	for _, a := range announcements {
		if a.ID == id && allowedPeerIP(a.Addr.Addr(), false) {
			found = append(found, a.Addr)
		}
	}
	rand.Shuffle(len(found), func(i, j int) { found[i], found[j] = found[j], found[i] })
	var picked []netip.AddrPort
	seen := make(map[netip.AddrPort]bool)
	perIP := make(map[netip.Addr]int)
	for _, address := range found {
		if len(picked) == maxCandidates {
			break
		}
		if seen[address] || perIP[address.Addr()] == maxCandidatesPerIP {
			continue
		}
		seen[address] = true
		perIP[address.Addr()]++
		picked = append(picked, address)
	}
	return picked
}
