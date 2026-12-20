package intent

import (
	"errors"
	"maps"
)

// Installation is invocation-local evidence and the one operation being
// checked. View adapts it to the native clients without changing declarations.
type Installation struct {
	Machines                    map[string]Machine
	SystemUID, Joining, Pending string
}

func (s Installation) View(c Config) Config {
	c.Machines = maps.Clone(s.Machines)
	c.Cluster.Trust.SystemUID, c.Cluster.Trust.Joining, c.Cluster.Trust.Pending = s.SystemUID, s.Joining, s.Pending
	if c.Tunnel != nil {
		t := *c.Tunnel
		t.Peers = maps.Clone(t.Peers)
		maps.DeleteFunc(t.Peers, func(name string, _ WireGuardPeer) bool {
			_, present := s.Machines[name]
			return !present
		})
		c.Tunnel = &t
	}
	// Secondary VPNs and external peers are independent of node admission.
	return c
}

// WithPreparedPeer adds only a network assignment to a host's target
// topology. The worker is still outside the authenticated machine set.
func (t ResolvedNetwork) WithPreparedPeer(name string, peer WireGuardPeer) *ResolvedNetwork {
	t.Peers = maps.Clone(t.Peers)
	if t.Peers == nil {
		t.Peers = map[string]WireGuardPeer{}
	}
	t.Peers[name] = peer
	return &t
}

// A waiting worker is a declaration, not a member. Dropping the peer of
// an already identified machine must never turn it into an install target.
func (c Config) waiting(name string) bool {
	m := c.Machines[name]
	if c.Tunnel == nil || m.Role != "worker" || !m.NeedsDiscovery() {
		return false
	}
	_, assigned := c.Tunnel.Peers[name]
	return !assigned
}

// InstallTarget reports the initial control plane or the member selected
// by the installer. Waiting declarations alone identify no active target.
func (c Config) InstallTarget() string {
	t := c.Cluster.Trust
	if t.SystemUID == "" {
		if c.Tunnel != nil {
			return c.Tunnel.Hub
		}
		if len(c.Machines) == 1 {
			return c.Names()[0]
		}
		return ""
	}
	return t.Joining
}

// NeedsInstallation distinguishes incomplete inventories from those
// eligible for normal reconciliation. This is not a validation check.
func (c Config) NeedsInstallation() bool {
	t := c.Cluster.Trust
	if t.SystemUID == "" || t.Pending != "" || t.Joining != "" {
		return true
	}
	for name := range c.Machines {
		if c.waiting(name) {
			return true
		}
	}
	return false
}

func (c Config) enrollment() Installation {
	t := c.Cluster.Trust
	nodes := maps.Clone(c.Machines)
	maps.DeleteFunc(nodes, func(n string, _ Machine) bool { return c.waiting(n) })
	return Installation{Machines: nodes, SystemUID: t.SystemUID, Joining: t.Joining, Pending: t.Pending}
}

// Enrolled keeps the active installation target, excluding waiting declarations.
func (c Config) Enrolled() Config { return c.enrollment().View(c) }

func (c Config) validateTarget() error {
	t := c.Cluster.Trust
	name := c.InstallTarget()
	m, ok := c.Machines[name]
	if !ok {
		return errors.New("installation target is missing from the verified Machine inventory")
	}
	if m.Uplink() == "" || m.Hostname == "" || m.NeedsDiscovery() {
		return errors.New("installation requires a verified Machine identity, hostname and uplink")
	}
	if t.Joining == "" {
		if t.SystemUID != "" || len(c.enrollment().Machines) != 1 || m.Role != "controlplane" {
			return errors.New("only the first control plane may initialize a cluster")
		}
		return nil
	}
	if !UUID(t.SystemUID) || name != t.Joining || c.Tunnel == nil || name == c.Tunnel.Hub || t.Pending == StartingEtcd {
		return errors.New("member join needs a bound cluster and a distinct gateway and cannot initialize etcd")
	}
	if m.Role != "worker" && (m.Role != "controlplane" || !c.Tunnel.ControlPlanes[name] || !c.Tunnel.HasManagementPeer()) {
		return errors.New("joining a control plane requires a declared control plane and an existing recovery gateway")
	}
	return nil
}

// MatchesDiscovery is checked both on discovery and immediately before
// preparing installation. Supplied facts are constraints, never suggestions.
func (request Machine) MatchesDiscovery(name string, actual Machine) bool {
	p, got := request.Provisioning, actual.Provisioning
	if p == nil || got == nil || got.HostKey == "" || got.Link == "" || got.AdminIPv4 == "" ||
		actual.NeedsDiscovery() || request.Role != actual.Role ||
		!request.NeedsDiscovery() && request.Identity != actual.Identity ||
		actual.Address != p.Address || got.Address != p.Address {
		return false
	}
	host := request.NodeHostname(name)
	if actual.Hostname != host || request.Arch != "" && actual.Arch != request.Arch || request.Firmware != "" && actual.Firmware != request.Firmware {
		return false
	}
	port := p.Port
	if port == 0 {
		port = 22
	}
	user := p.User
	if user == "" {
		user = "debian"
	}
	return got.User == user && got.Port == port && (p.HostKey == "" || p.HostKey == got.HostKey) &&
		(p.Link == "" || p.Link == got.Link) && (p.AdminIPv4 == "" || p.AdminIPv4 == got.AdminIPv4)
}

// JoinNetworks selects the registered and extended memberships for health
// checks. Neither view is evidence of a machine's previous configuration.
func (c Config) JoinNetworks() (before, after Config, err error) {
	name := c.Cluster.Trust.Joining
	if name == "" || c.ValidateCredentials() != nil {
		return Config{}, Config{}, errors.New("expected one verified member installation target")
	}
	s := c.enrollment()
	s.Joining, s.Pending = "", ""
	after = s.View(c)
	delete(s.Machines, name)
	before = s.View(c)
	if before.Validate() != nil || after.Validate() != nil {
		return Config{}, Config{}, errors.New("invalid enrolled machines before or after a member join")
	}
	return before, after, nil
}
