package network

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// fakeLAN is a network whose addresses a test can change.
type fakeLAN struct {
	mu           sync.Mutex
	ifaces       []lanInterface
	scanErr      error
	advertiseErr error
	started      [][]string // addresses of each advertisement, in order
	active       int
}

func lan(name string, index int, ips ...string) lanInterface {
	result := lanInterface{iface: net.Interface{Name: name, Index: index, Flags: net.FlagUp | net.FlagMulticast}}
	for _, ip := range ips {
		result.ips = append(result.ips, netip.MustParseAddr(ip))
	}
	return result
}

func (f *fakeLAN) monitor() *Monitor {
	m := NewMonitor("Relay", "relay", "node", 8080, true)
	m.scan = func() ([]lanInterface, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.ifaces, f.scanErr
	}
	m.advertise = func(ifaces []lanInterface) (func(), error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(ifaces) == 0 {
			return nil, errors.New("no interfaces")
		}
		if f.advertiseErr != nil {
			return nil, f.advertiseErr
		}
		f.started = append(f.started, orderedIPs(ifaces))
		f.active++
		return func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.active--
		}, nil
	}
	return m
}

func (f *fakeLAN) set(scanErr, advertiseErr error, ifaces ...lanInterface) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scanErr, f.advertiseErr, f.ifaces = scanErr, advertiseErr, ifaces
}

func TestMonitorFollowsAddressChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fakeLAN{ifaces: []lanInterface{lan("wlan0", 1, "192.168.1.5")}}
		m := f.monitor()
		if status := m.Check(); !status.MDNS || !slices.Equal(status.IPs, []string{"192.168.1.5"}) {
			t.Fatalf("initial status: %+v", status)
		}
		var changes []Status
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			m.Run(ctx, func(status Status) { changes = append(changes, status) })
		}()
		tick := func() {
			time.Sleep(monitorInterval)
			synctest.Wait()
		}
		expect := func(label string, count, advertisements, active int) {
			t.Helper()
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(changes) != count || len(f.started) != advertisements || f.active != active {
				t.Fatalf("%s: %d changes, %d advertisements, %d active", label, len(changes), len(f.started), f.active)
			}
		}
		tick()
		expect("unchanged", 0, 1, 1)

		f.set(nil, nil, lan("wlan0", 1, "192.168.1.77"))
		tick()
		expect("new address", 1, 2, 1)
		if got := changes[0]; !got.MDNS || !slices.Equal(got.IPs, []string{"192.168.1.77"}) || !slices.Equal(f.started[1], got.IPs) {
			t.Fatalf("new address: %+v, advertised %v", got, f.started[1])
		}

		// No network: the addresses go away, once, without an error loop.
		f.set(nil, nil)
		tick()
		tick()
		expect("no network", 2, 2, 0)
		if got := changes[1]; got.MDNS || len(got.IPs) != 0 {
			t.Fatalf("no network: %+v", got)
		}

		// The network returns before multicast works: addresses first, mDNS on a retry.
		f.set(nil, errors.New("not ready"), lan("wlan0", 1, "10.0.0.4"))
		tick()
		tick()
		expect("mDNS not ready", 3, 2, 0)
		f.set(nil, nil, lan("wlan0", 1, "10.0.0.4"))
		tick()
		expect("mDNS ready", 4, 3, 1)

		// A failed scan keeps the last good state.
		f.set(errors.New("scan failed"), nil)
		tick()
		expect("failed scan", 4, 3, 1)
		f.set(nil, nil, lan("wlan0", 1, "10.0.0.4"))
		tick()
		expect("scan works again", 4, 3, 1)

		cancel()
		<-done
		expect("stopped", 4, 3, 0)
		m.Stop()
		expect("stopped twice", 4, 3, 0)
	})
}

func TestMonitorReadvertisesAfterSleep(t *testing.T) {
	f := &fakeLAN{ifaces: []lanInterface{lan("en0", 1, "192.168.1.5")}}
	m := f.monitor()
	clock := time.Unix(1_000_000, 0)
	m.now = func() time.Time { return clock }
	m.Check()
	clock = clock.Add(monitorInterval)
	if m.refresh() {
		t.Fatal("ordinary interval taken for sleep")
	}
	clock = clock.Add(-time.Hour)
	if m.refresh() {
		t.Fatal("clock set back taken for sleep")
	}
	clock = clock.Add(8 * time.Hour)
	if !m.refresh() || len(f.started) != 2 || f.active != 1 {
		t.Fatalf("wake: %d advertisements, %d active", len(f.started), f.active)
	}
}

func TestMonitorWithoutMDNS(t *testing.T) {
	m := NewMonitor("Relay", "relay", "node", 8080, false)
	m.scan = func() ([]lanInterface, error) { return []lanInterface{lan("en0", 1, "192.168.1.5")}, nil }
	if status := m.Check(); status.MDNS || status.MDNSErr != nil || len(status.IPs) != 1 {
		t.Fatalf("status: %+v", status)
	}
	if m.refresh() {
		t.Fatal("disabled mDNS retried")
	}
}
