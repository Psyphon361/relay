package network

import (
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/miekg/dns"
)

func TestLANAddressSelection(t *testing.T) {
	ifaces := []net.Interface{
		{Name: "wlan0", Flags: net.FlagUp},
		{Name: "en0", Flags: net.FlagUp},
		{Name: "eth1", Flags: 0},
		{Name: "lo0", Flags: net.FlagUp | net.FlagLoopback},
	}
	for _, name := range []string{"Docker0", "Veth123", "br-123", "utun0", "wg0", "Tailscale0", "VMnet1", "vEthernet (WSL)", "WSL0", "Loopback Pseudo-Interface"} {
		ifaces = append(ifaces, net.Interface{Name: name, Flags: net.FlagUp})
	}
	addresses := map[string][]string{
		"wlan0": {"192.168.1.2", "10.2.0.1", "172.31.0.8", "8.8.8.8", "2001:db8::1", "127.0.0.1", "0.0.0.0", "224.0.0.1"},
		"en0":   {"192.168.1.10", "10.2.0.1", "172.16.0.1", "172.32.0.1", "172.15.0.1"},
	}
	lan, err := collectLANInterfaces(ifaces, func(iface net.Interface) ([]net.Addr, error) {
		var addrs []net.Addr
		ips, okay := addresses[iface.Name]
		if !okay {
			t.Errorf("queried inactive or virtual interface %q", iface.Name)
		}
		for _, ip := range ips {
			addrs = append(addrs, &net.IPNet{IP: net.ParseIP(ip), Mask: net.CIDRMask(24, 32)})
		}
		return addrs, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"10.2.0.1", "172.16.0.1", "172.31.0.8", "192.168.1.2", "192.168.1.10", "8.8.8.8", "172.15.0.1", "172.32.0.1"}
	if got := orderedIPs(lan); !slices.Equal(got, want) {
		t.Fatalf("addresses = %v, want %v", got, want)
	}
	if got := lan[1].nets[0].Masked().String(); got != "192.168.1.0/24" || len(lan[1].nets) != len(lan[1].ips) {
		t.Fatalf("subnets: %v", lan[1].nets)
	}
	slices.Reverse(lan)
	if got := orderedIPs(lan); !slices.Equal(got, want) {
		t.Fatalf("reversed interfaces gave %v, want %v", got, want)
	}
}

func TestLANAddressFailure(t *testing.T) {
	unavailable := errors.New("addresses unavailable")
	_, err := collectLANInterfaces([]net.Interface{{Name: "eth0", Flags: net.FlagUp}}, func(net.Interface) ([]net.Addr, error) {
		return nil, unavailable
	})
	if !errors.Is(err, unavailable) {
		t.Fatalf("error = %v, want %v", err, unavailable)
	}
}

func TestBuildShareURLs(t *testing.T) {
	urls, mdnsURL := BuildShareURLs([]string{"192.168.1.2", "10.0.0.1"}, 8080, "relay-node")
	want := []string{"http://192.168.1.2:8080", "http://10.0.0.1:8080"}
	if !slices.Equal(urls, want) || mdnsURL != "http://relay-node.local:8080" {
		t.Fatalf("urls = %v, mDNS URL = %q", urls, mdnsURL)
	}
	urls, mdnsURL = BuildShareURLs(nil, 8080, "")
	if len(urls) != 0 || mdnsURL != "" {
		t.Fatalf("empty addresses gave urls = %v, mDNS URL = %q", urls, mdnsURL)
	}
}

func TestRelayServiceRecords(t *testing.T) {
	service, err := newRelayService("Relay node", "relay-node", "node-123", 8080, []net.IP{net.ParseIP("192.168.1.2")})
	if err != nil {
		t.Fatal(err)
	}
	var foundPTR, foundSRV, foundTXT, foundA bool
	for _, record := range service.Records(dns.Question{Name: "_relay._tcp.local.", Qtype: dns.TypePTR}) {
		switch record := record.(type) {
		case *dns.PTR:
			foundPTR = record.Ptr == "Relay node._relay._tcp.local."
		case *dns.SRV:
			foundSRV = record.Target == "relay-node.local." && record.Port == 8080
		case *dns.TXT:
			foundTXT = slices.Equal(record.Txt, []string{"id=node-123", "name=Relay node", "version=v1"})
		case *dns.A:
			foundA = record.Hdr.Name == "relay-node.local." && record.A.Equal(net.ParseIP("192.168.1.2"))
		}
	}
	if !foundPTR || !foundSRV || !foundTXT || !foundA {
		t.Fatalf("record mismatch: PTR=%t SRV=%t TXT=%t A=%t", foundPTR, foundSRV, foundTXT, foundA)
	}
	// Direct host resolution is needed by browsers using the share URL.
	records := service.Records(dns.Question{Name: "relay-node.local.", Qtype: dns.TypeA})
	if len(records) != 1 || records[0].Header().Name != "relay-node.local." {
		t.Fatalf("host lookup returned %v", records)
	}
}

func TestStartMDNSLifecycle(t *testing.T) {
	shutdown, err := StartMDNS("Relay test", "relay-test", "test-node", 8080)
	if err != nil {
		t.Skipf("multicast unavailable: %v", err)
	}
	var calls sync.WaitGroup
	for range 3 {
		calls.Go(shutdown)
	}
	calls.Wait()
	shutdown()
}

func TestRenderASCIIQR(t *testing.T) {
	qr, err := RenderASCIIQR("http://192.168.1.2:8080")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(qr, "\n"), "\n")
	if len(lines) < 10 || len(lines) > 30 || !strings.ContainsAny(qr, "█▀▄") {
		t.Fatalf("unexpected compact QR dimensions or contents: %q", qr)
	}
	if _, err := RenderASCIIQR(strings.Repeat("x", 10000)); err == nil {
		t.Fatal("expected error for unencodable content")
	}
}
