package network

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/net/ipv4"
)

const (
	relayService = "_relay._tcp.local."
	// maxAnnouncements bounds memory when someone floods the network.
	maxAnnouncements = 256
	maxReadErrors    = 10
)

var mdnsGroup = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}

// Announcement is one mDNS reply from a Relay. Replies are never merged: anyone
// can claim any name or ID, so a false reply must not hide a real one. Addr is
// always where the reply came from, on the subnet it arrived on.
type Announcement struct {
	ID   string
	Addr netip.AddrPort
}

// BrowseRelays asks for Relays once on each LAN interface and returns every
// reply that arrives before the timeout.
func BrowseRelays(ctx context.Context, timeout time.Duration) []Announcement {
	ifaces, err := localInterfaces()
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var mu sync.Mutex
	var found []Announcement
	var wait sync.WaitGroup
	for _, iface := range ifaces {
		if iface.iface.Flags&net.FlagMulticast == 0 {
			continue
		}
		wait.Go(func() {
			browseInterface(ctx, iface, func(a Announcement) bool {
				mu.Lock()
				defer mu.Unlock()
				if len(found) >= maxAnnouncements {
					return false
				}
				found = append(found, a)
				return true
			})
		})
	}
	wait.Wait()
	return found
}

func browseInterface(ctx context.Context, iface lanInterface, report func(Announcement) bool) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: iface.ips[0].AsSlice()})
	if err != nil {
		return
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	// Binding to an address does not choose the interface for multicast.
	if err := ipv4.NewPacketConn(conn).SetMulticastInterface(&iface.iface); err != nil {
		return
	}
	query := dns.Msg{Question: []dns.Question{{Name: relayService, Qtype: dns.TypePTR, Qclass: dns.ClassINET | 1<<15}}} // unicast reply
	packet, err := query.Pack()
	if err != nil {
		return
	}
	if _, err := conn.WriteToUDP(packet, mdnsGroup); err != nil {
		return
	}
	buffer := make([]byte, 9000) // the mDNS packet size limit
	for failures := 0; failures < maxReadErrors; {
		n, sender, err := conn.ReadFromUDPAddrPort(buffer)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			failures++
			continue
		}
		if a, ok := parseAnnouncement(buffer[:n], sender.Addr().Unmap(), iface.nets); ok && !report(a) {
			return
		}
	}
}

// parseAnnouncement reads one packet on its own. A Relay puts everything needed
// into a single reply. A device can only announce its own address: otherwise it
// could make this host connect anywhere, such as into a VPN.
func parseAnnouncement(packet []byte, sender netip.Addr, nets []netip.Prefix) (Announcement, bool) {
	if !slices.ContainsFunc(nets, func(subnet netip.Prefix) bool { return subnet.Contains(sender) }) {
		return Announcement{}, false
	}
	var msg dns.Msg
	if err := msg.Unpack(packet); err != nil || !msg.Response {
		return Announcement{}, false
	}
	records := append(msg.Answer, msg.Extra...)
	var id, instance string
	for _, record := range records {
		txt, ok := record.(*dns.TXT)
		if !ok || !strings.HasSuffix(strings.ToLower(txt.Hdr.Name), "."+relayService) {
			continue
		}
		for _, field := range txt.Txt {
			if value, ok := strings.CutPrefix(field, "id="); ok && strings.TrimSpace(value) != "" {
				id, instance = value, txt.Hdr.Name
			}
		}
		break
	}
	if id == "" {
		return Announcement{}, false
	}
	var service *dns.SRV
	for _, record := range records {
		if srv, ok := record.(*dns.SRV); ok && strings.EqualFold(srv.Hdr.Name, instance) && srv.Port != 0 {
			service = srv
			break
		}
	}
	if service == nil {
		return Announcement{}, false
	}
	for _, record := range records {
		address, ok := record.(*dns.A)
		if !ok || !strings.EqualFold(address.Hdr.Name, service.Target) {
			continue
		}
		if ip, ok := netip.AddrFromSlice(address.A.To4()); ok && ip == sender {
			return Announcement{ID: id, Addr: netip.AddrPortFrom(ip, service.Port)}, true
		}
	}
	return Announcement{}, false
}
