package network

import (
	"context"
	"net"
	"slices"
	"time"
)

const (
	monitorInterval = 5 * time.Second
	// sleepThreshold is how far the wall clock must run past the interval before
	// the computer is assumed to have slept.
	sleepThreshold = 30 * time.Second
)

// Status describes the LAN as last seen by a Monitor.
type Status struct {
	IPs     []string
	MDNS    bool // whether mDNS records are being served
	ScanErr error
	MDNSErr error
}

// Monitor keeps mDNS records in step with the computer's LAN addresses.
// Check, Run and Stop must not be called concurrently.
type Monitor struct {
	interval  time.Duration
	scan      func() ([]lanInterface, error)
	advertise func([]lanInterface) (func(), error) // nil when mDNS is disabled
	now       func() time.Time

	started bool
	checked time.Time
	ifaces  []lanInterface
	status  Status
	stop    func()
}

// NewMonitor prepares a monitor. Nothing is advertised until Check or Run.
func NewMonitor(instanceName, hostLabel, nodeID string, port int, mdns bool) *Monitor {
	m := &Monitor{interval: monitorInterval, scan: localInterfaces, now: time.Now}
	if mdns {
		m.advertise = func(ifaces []lanInterface) (func(), error) {
			return startMDNS(ifaces, instanceName, hostLabel, nodeID, port)
		}
	}
	return m
}

// Check looks at the network once and returns its state.
func (m *Monitor) Check() Status {
	m.refresh()
	return m.status
}

// Run checks the network until ctx is canceled, then stops advertising. It calls
// onChange after an address change, a wake from sleep, or an mDNS state change.
func (m *Monitor) Run(ctx context.Context, onChange func(Status)) {
	defer m.Stop()
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if m.refresh() && ctx.Err() == nil {
				onChange(m.status)
			}
		}
	}
}

// Stop withdraws the mDNS records. It may be called more than once.
func (m *Monitor) Stop() {
	if m.stop != nil {
		m.stop()
		m.stop = nil
	}
	m.status.MDNS = false
}

func (m *Monitor) refresh() bool {
	// Monotonic time can stand still during sleep, so compare wall clocks.
	now := m.now().Round(0)
	woke := m.started && now.Sub(m.checked) > m.interval+sleepThreshold
	m.checked = now
	ifaces, err := m.scan()
	if err != nil {
		// Keep the last good state; a failed scan does not mean the network went away.
		m.status.ScanErr = err
		m.started = true
		return false
	}
	changed := !m.started || woke || !sameInterfaces(m.ifaces, ifaces)
	// Advertising can fail while an interface is still coming up, so try again.
	retry := m.advertise != nil && !m.status.MDNS && len(ifaces) != 0
	m.started, m.ifaces, m.status.ScanErr = true, ifaces, nil
	if !changed && !retry {
		return false
	}
	m.Stop()
	m.status.IPs, m.status.MDNSErr = orderedIPs(ifaces), nil
	if m.advertise != nil {
		stop, err := m.advertise(ifaces)
		m.stop, m.status.MDNS, m.status.MDNSErr = stop, err == nil, err
	}
	return changed || m.status.MDNS
}

func sameInterfaces(a, b []lanInterface) bool {
	return slices.EqualFunc(a, b, func(x, y lanInterface) bool {
		return x.iface.Index == y.iface.Index && x.iface.Name == y.iface.Name &&
			x.iface.Flags&net.FlagMulticast == y.iface.Flags&net.FlagMulticast &&
			slices.Equal(x.ips, y.ips)
	})
}
