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
	type candidate struct {
		address netip.AddrPort
		sender  netip.Addr
	}
	// A reply sent from the address it advertises is more likely to be genuine.
	var direct, indirect []candidate
	for _, a := range announcements {
		if a.ID != id {
			continue
		}
		for _, address := range a.Addrs {
			if !allowedPeerIP(address.Addr(), false) {
				continue
			}
			if address.Addr() == a.Sender {
				direct = append(direct, candidate{address, a.Sender})
			} else {
				indirect = append(indirect, candidate{address, a.Sender})
			}
		}
	}
	var picked []netip.AddrPort
	seen := make(map[netip.AddrPort]bool)
	perIP, perSender := make(map[netip.Addr]int), make(map[netip.Addr]int)
	for _, group := range [][]candidate{direct, indirect} {
		rand.Shuffle(len(group), func(i, j int) { group[i], group[j] = group[j], group[i] })
		for _, c := range group {
			ip := c.address.Addr()
			if len(picked) == maxCandidates {
				return picked
			}
			if seen[c.address] || perIP[ip] == maxCandidatesPerIP || perSender[c.sender] == maxCandidatesPerIP {
				continue
			}
			seen[c.address] = true
			perIP[ip]++
			perSender[c.sender]++
			picked = append(picked, c.address)
		}
	}
	return picked
}
