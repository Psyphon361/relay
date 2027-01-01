// Package network discovers local Relay endpoints and advertises them via mDNS.
package network

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/hashicorp/mdns"
	"github.com/skip2/go-qrcode"
)

type lanInterface struct {
	iface net.Interface
	ips   []netip.Addr
	nets  []netip.Prefix // the subnets that are directly reachable
}

func isLANInterface(iface net.Interface) bool {
	if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
		return false
	}
	name := strings.ToLower(iface.Name)
	for _, prefix := range []string{"docker", "veth", "br-", "utun", "wg", "tailscale", "vmnet", "vethernet", "wsl", "loopback"} {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	return true
}

func collectLANInterfaces(ifaces []net.Interface, addrs func(net.Interface) ([]net.Addr, error)) ([]lanInterface, error) {
	var found []lanInterface
	var addressErrors []error
	for _, iface := range ifaces {
		if !isLANInterface(iface) {
			continue
		}
		addresses, err := addrs(iface)
		if err != nil {
			addressErrors = append(addressErrors, fmt.Errorf("interface %s: %w", iface.Name, err))
			continue
		}
		var ips []netip.Addr
		var nets []netip.Prefix
		for _, address := range addresses {
			var ip net.IP
			switch address := address.(type) {
			case *net.IPNet:
				ip = address.IP
			case *net.IPAddr:
				ip = address.IP
			}
			if ip.To4() == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
				continue
			}
			addr, _ := netip.AddrFromSlice(ip.To4())
			ips = append(ips, addr)
			if subnet, err := netip.ParsePrefix(address.String()); err == nil {
				nets = append(nets, subnet)
			}
		}
		if len(ips) != 0 {
			found = append(found, lanInterface{iface: iface, ips: ips, nets: nets})
		}
	}
	if len(found) == 0 && len(addressErrors) != 0 {
		return nil, errors.Join(addressErrors...)
	}
	return found, nil
}

func localInterfaces() ([]lanInterface, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	return collectLANInterfaces(ifaces, func(iface net.Interface) ([]net.Addr, error) {
		return iface.Addrs()
	})
}

func orderedIPs(ifaces []lanInterface) []string {
	var ips []netip.Addr
	seen := make(map[netip.Addr]bool)
	for _, iface := range ifaces {
		for _, ip := range iface.ips {
			if !seen[ip] {
				seen[ip] = true
				ips = append(ips, ip)
			}
		}
	}
	sort.Slice(ips, func(i, j int) bool {
		if ips[i].IsPrivate() != ips[j].IsPrivate() {
			return ips[i].IsPrivate()
		}
		return ips[i].Compare(ips[j]) < 0
	})
	result := make([]string, 0, len(ips))
	for _, ip := range ips {
		result = append(result, ip.String())
	}
	return result
}

// DetectLANIPs returns active physical LAN IPv4 addresses, with private ranges first.
func DetectLANIPs() ([]string, error) {
	ifaces, err := localInterfaces()
	if err != nil {
		return nil, err
	}
	return orderedIPs(ifaces), nil
}

// BuildShareURLs constructs HTTP endpoints for the supplied addresses and mDNS host label.
func BuildShareURLs(ips []string, port int, mdnsHost string) (urls []string, mdnsURL string) {
	portString := strconv.Itoa(port)
	urls = make([]string, 0, len(ips))
	for _, ip := range ips {
		urls = append(urls, "http://"+net.JoinHostPort(ip, portString))
	}
	if mdnsHost != "" {
		mdnsURL = "http://" + net.JoinHostPort(mdnsHost+".local", portString)
	}
	return urls, mdnsURL
}

func newRelayService(instanceName, hostLabel, nodeID string, port int, ips []net.IP) (*mdns.MDNSService, error) {
	if hostLabel == "" || strings.Contains(hostLabel, ".") {
		return nil, fmt.Errorf("invalid mDNS host label %q", hostLabel)
	}
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid mDNS port %d", port)
	}
	if len(ips) == 0 {
		return nil, errors.New("no LAN addresses for mDNS")
	}
	return mdns.NewMDNSService(instanceName, "_relay._tcp", "local.", hostLabel+".local.", port, ips,
		[]string{"id=" + nodeID, "name=" + instanceName, "version=v1"})
}

// StartMDNS publishes Relay on active multicast-capable LAN interfaces.
// The returned shutdown function may safely be called more than once.
func StartMDNS(instanceName, hostLabel, nodeID string, port int) (shutdown func(), err error) {
	ifaces, err := localInterfaces()
	if err != nil {
		return nil, err
	}
	return startMDNS(ifaces, instanceName, hostLabel, nodeID, port)
}

func startMDNS(ifaces []lanInterface, instanceName, hostLabel, nodeID string, port int) (shutdown func(), err error) {
	var servers []*mdns.Server
	var startErrors []error
	stop := func() {
		for _, server := range servers {
			_ = server.Shutdown()
		}
	}
	for _, iface := range ifaces {
		if iface.iface.Flags&net.FlagMulticast == 0 {
			continue
		}
		ips := make([]net.IP, 0, len(iface.ips))
		for _, ip := range iface.ips {
			ips = append(ips, net.IP(ip.AsSlice()))
		}
		service, err := newRelayService(instanceName, hostLabel, nodeID, port, ips)
		if err != nil {
			stop()
			return nil, err
		}
		server, err := mdns.NewServer(&mdns.Config{Zone: service, Iface: &iface.iface})
		if err != nil {
			startErrors = append(startErrors, fmt.Errorf("interface %s: %w", iface.iface.Name, err))
			continue
		}
		servers = append(servers, server)
	}
	if len(servers) == 0 {
		if len(startErrors) != 0 {
			return nil, errors.Join(startErrors...)
		}
		return nil, errors.New("no multicast-capable LAN interfaces for mDNS")
	}
	return sync.OnceFunc(stop), nil
}

// RenderASCIIQR renders a compact terminal QR code for a share URL.
func RenderASCIIQR(url string) (string, error) {
	qr, err := qrcode.New(url, qrcode.Medium)
	if err != nil {
		return "", err
	}
	return qr.ToSmallString(false), nil
}
