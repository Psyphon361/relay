package federation

import (
	"fmt"
	"net/netip"
	"slices"
	"testing"

	"relay/internal/network"
)

func announce(id, sender string, addresses ...string) network.Announcement {
	a := network.Announcement{ID: id, Sender: netip.MustParseAddr(sender)}
	for _, address := range addresses {
		a.Addrs = append(a.Addrs, netip.MustParseAddrPort(address))
	}
	return a
}

func TestRecoveryCandidates(t *testing.T) {
	real := netip.MustParseAddrPort("192.168.1.77:8080")
	announcements := []network.Announcement{
		announce("other", "192.168.1.20", "192.168.1.20:8080"),
		announce("peer", "192.168.1.30", "8.8.8.8:80", "127.0.0.1:8080", "169.254.169.254:80"),
	}
	// One device answers first, many times, with many addresses.
	for port := range 50 {
		announcements = append(announcements, announce("peer", "192.168.1.66",
			fmt.Sprintf("192.168.1.66:%d", 9000+port), fmt.Sprintf("192.168.1.%d:8080", 100+port), real.String()))
	}
	announcements = append(announcements, announce("peer", "192.168.1.77", real.String()))
	firsts := make(map[netip.AddrPort]bool)
	for range 200 {
		got := RecoveryCandidates(announcements, "peer")
		at := slices.Index(got, real)
		if at < 0 || at > 2 {
			t.Fatalf("real address at %d of %v", at, got)
		}
		perIP := make(map[netip.Addr]int)
		for _, address := range got {
			if perIP[address.Addr()]++; perIP[address.Addr()] > 2 || !address.Addr().IsPrivate() {
				t.Fatalf("candidates: %v", got)
			}
		}
		firsts[got[0]] = true
	}
	if len(firsts) < 2 {
		t.Fatal("candidates are not in random order")
	}

	// Many devices claiming the ID are limited too.
	announcements = nil
	for i := range 40 {
		ip := fmt.Sprintf("192.168.1.%d", 10+i)
		announcements = append(announcements, announce("peer", ip, ip+":8080"))
	}
	if got := RecoveryCandidates(announcements, "peer"); len(got) != 8 {
		t.Fatalf("%d candidates", len(got))
	}
}
