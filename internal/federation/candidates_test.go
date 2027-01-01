package federation

import (
	"fmt"
	"net/netip"
	"slices"
	"testing"

	"relay/internal/network"
)

func announce(id, address string) network.Announcement {
	return network.Announcement{ID: id, Addr: netip.MustParseAddrPort(address)}
}

func TestRecoveryCandidates(t *testing.T) {
	real := netip.MustParseAddrPort("192.168.1.77:8080")
	announcements := []network.Announcement{announce("other", "192.168.1.20:8080")}
	for _, address := range []string{"8.8.8.8:80", "127.0.0.1:8080", "169.254.169.254:80"} {
		announcements = append(announcements, announce("peer", address))
	}
	// One device answers first and many times.
	for port := range 50 {
		announcements = append(announcements, announce("peer", fmt.Sprintf("192.168.1.66:%d", 9000+port)))
	}
	announcements = append(announcements, announce("peer", real.String()))
	firsts := make(map[netip.AddrPort]bool)
	for range 200 {
		got := RecoveryCandidates(announcements, "peer")
		if len(got) != 3 || !slices.Contains(got, real) {
			t.Fatalf("candidates: %v", got)
		}
		firsts[got[0]] = true
	}
	if len(firsts) < 2 {
		t.Fatal("candidates are not in random order")
	}

	// Many devices claiming the ID are limited too.
	announcements = nil
	for i := range 40 {
		announcements = append(announcements, announce("peer", fmt.Sprintf("192.168.1.%d:8080", 10+i)))
	}
	if got := RecoveryCandidates(announcements, "peer"); len(got) != 8 {
		t.Fatalf("%d candidates", len(got))
	}
}
