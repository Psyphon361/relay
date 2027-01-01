package network

import (
	"net"
	"net/netip"
	"testing"

	"github.com/miekg/dns"
)

// relayReply is what a Relay's own mDNS responder answers.
func relayReply(t *testing.T, name, id string, port int, ips ...string) []byte {
	t.Helper()
	var addresses []net.IP
	for _, ip := range ips {
		addresses = append(addresses, net.ParseIP(ip))
	}
	service, err := newRelayService(name, "relay", id, port, addresses)
	if err != nil {
		t.Fatal(err)
	}
	msg := dns.Msg{MsgHdr: dns.MsgHdr{Response: true}, Compress: true,
		Answer: service.Records(dns.Question{Name: relayService, Qtype: dns.TypePTR})}
	packet, err := msg.Pack()
	if err != nil {
		t.Fatal(err)
	}
	return packet
}

func TestParseAnnouncement(t *testing.T) {
	sender := netip.MustParseAddr("192.168.1.50")
	nets := []netip.Prefix{netip.MustParsePrefix("10.8.0.2/24"), netip.MustParsePrefix("192.168.1.2/24")}
	// Two devices with the same name stay apart.
	for _, id := range []string{"real", "impostor"} {
		a, ok := parseAnnouncement(relayReply(t, "Living Room (TV)", id, 8090, "10.0.0.5", "192.168.1.50"), sender, nets)
		if !ok || a.ID != id || a.Addr != netip.MustParseAddrPort("192.168.1.50:8090") {
			t.Fatalf("announcement: %+v %t", a, ok)
		}
	}

	good := relayReply(t, "TV", "real", 8090, "192.168.1.50")
	change := func(edit func(*dns.Msg)) []byte {
		var msg dns.Msg
		if err := msg.Unpack(good); err != nil {
			t.Fatal(err)
		}
		edit(&msg)
		packet, err := msg.Pack()
		if err != nil {
			t.Fatal(err)
		}
		return packet
	}
	without := func(kind uint16) []byte {
		return change(func(m *dns.Msg) {
			var kept []dns.RR
			for _, record := range m.Answer {
				if record.Header().Rrtype != kind {
					kept = append(kept, record)
				}
			}
			m.Answer = kept
		})
	}
	for name, packet := range map[string][]byte{
		"empty": nil, "garbage": []byte("not dns"), "truncated": good[:len(good)/2],
		"query":      change(func(m *dns.Msg) { m.Response = false }),
		"no text":    without(dns.TypeTXT),
		"no service": without(dns.TypeSRV),
		"no address": without(dns.TypeA),
		"no ID":      relayReply(t, "TV", " ", 8090, "192.168.1.50"),
	} {
		if a, ok := parseAnnouncement(packet, sender, nets); ok {
			t.Errorf("%s accepted: %+v", name, a)
		}
	}

	// Nobody can point this host at another device or another network.
	for name, test := range map[string]struct{ sender, address string }{
		"another device":             {"192.168.1.66", "192.168.1.50"},
		"another network":            {"192.168.1.66", "10.20.0.5"},
		"another connected network":  {"192.168.1.66", "10.8.0.5"},
		"sender outside the subnet":  {"192.168.2.50", "192.168.2.50"},
		"sender in a remote network": {"10.20.0.5", "10.20.0.5"},
	} {
		if a, ok := parseAnnouncement(relayReply(t, "TV", "real", 8090, test.address), netip.MustParseAddr(test.sender), nets); ok {
			t.Errorf("%s accepted: %+v", name, a)
		}
	}
	if a, ok := parseAnnouncement(good, sender, nil); ok {
		t.Errorf("reply accepted on an interface without a subnet: %+v", a)
	}
}
