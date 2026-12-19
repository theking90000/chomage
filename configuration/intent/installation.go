package intent

import (
	"errors"
	"maps"
	"slices"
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
		maps.DeleteFunc(t.Peers, func(name string, _ TunnelPeer) bool {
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
func (t Tunnel) WithPreparedPeer(name string, peer TunnelPeer) *Tunnel {
	t.Peers = maps.Clone(t.Peers)
	t.Peers[name] = peer
	return &t
}

// Workers orders only unregistered targets. Reachable relays precede the
// outbound clients that need them. A partially prepared join resumes first.
func (s Installation) Workers(c Config) []string {
	names := slices.DeleteFunc(c.Names(), func(n string) bool {
		_, installed := s.Machines[n]
		return installed || c.Machines[n].Role != "worker"
	})
	rank := func(n string) int {
		if n == s.Joining {
			return 0
		}
		if t := c.Tunnel; t != nil && t.Members[t.Peers[n].Address].Relay {
			return 1
		}
		return 2
	}
	slices.SortStableFunc(names, func(a, b string) int { return rank(a) - rank(b) })
	return names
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

// InstallTarget selects exactly one machine from a validated draft.
// Pending work takes precedence over new declarations irrespective of
// file order. An empty target on a fresh instance allows interactive setup.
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
	if t.Joining != "" {
		return t.Joining
	}
	for _, name := range c.Names() {
		if c.waiting(name) {
			return name
		}
	}
	return ""
}

// NeedsInstallation distinguishes incomplete inventories from those
// eligible for normal reconciliation. This is not a validation check.
func (c Config) NeedsInstallation() bool {
	t := c.Cluster.Trust
	return t.SystemUID == "" || t.Pending != "" || c.InstallTarget() != ""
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
		return errors.New("Cluster has a pending installation but its Machine is missing, restore the matching Machine, Cluster and Key resources together from Git")
	}
	if m.Uplink() == "" || m.Hostname == "" || m.NeedsDiscovery() {
		return errors.New("pending installation needs the original enrolled Machine with its verified identity, restore it from the matching Git revision")
	}
	if t.Joining == "" {
		if t.SystemUID != "" || len(c.enrollment().Machines) != 1 || m.Role != "controlplane" {
			return errors.New("only the first control plane may initialize a cluster")
		}
		return nil
	}
	if !UUID(t.SystemUID) || name != t.Joining || c.Tunnel == nil || m.Role != "worker" || t.Pending == StartingEtcd {
		return errors.New("worker join needs a bound cluster and cannot initialize etcd")
	}
	return nil
}

// MatchesDiscovery is checked both on discovery and immediately before
// writing the new resource. Supplied facts are constraints, never suggestions.
func (request Machine) MatchesDiscovery(name string, actual Machine) bool {
	if !request.NeedsDiscovery() || actual.NeedsDiscovery() || actual.Provisioning == nil || request.Role != actual.Role || request.Address != actual.Address {
		return false
	}
	host := request.Hostname
	if host == "" {
		host = name
	}
	if actual.Hostname != host || request.Arch != "" && actual.Arch != request.Arch || request.Firmware != "" && actual.Firmware != request.Firmware {
		return false
	}
	if p := request.Provisioning; p != nil {
		if p.User != "" && p.User != actual.Provisioning.User || p.HostKey != "" && p.HostKey != actual.Provisioning.HostKey || p.Link != "" || p.AdminIPv4 != "" {
			return false
		}
		if p.Port != 0 {
			return p.Port == actual.Provisioning.Port
		}
	}
	return actual.Provisioning.Port == 22
}

// CanAdvance permits only one checkpoint transition. Publication and the
// protected archive each check the edge separately. A boot retry renews
// only the ciphertext and is checked by its own reservation path.
func (t Trust) CanAdvance(next Trust) bool {
	if t.TalosCA != next.TalosCA || t.KubernetesCA != next.KubernetesCA {
		return false
	}
	switch t.Pending {
	case Prepared:
		t.Pending = Installing
		return t == next
	case Installing:
		if t.Joining == "" {
			t.Pending = StartingEtcd
			return t.SystemUID == "" && t == next
		}
		t.Pending, t.Joining = "", ""
		return UUID(t.SystemUID) && t == next
	case StartingEtcd:
		return t.Joining == "" && t.SystemUID == "" && UUID(next.SystemUID) && next.Joining == "" && next.Pending == ""
	}
	return false
}

// JoinNetworks selects the registered and extended memberships for health
// checks. Neither view is evidence of a machine's previous configuration.
func (c Config) JoinNetworks() (before, after Config, err error) {
	name := c.Cluster.Trust.Joining
	if name == "" || c.ValidateCredentials() != nil {
		return Config{}, Config{}, errors.New("expected one verified worker installation target")
	}
	s := c.enrollment()
	s.Joining, s.Pending = "", ""
	after = s.View(c)
	delete(s.Machines, name)
	before = s.View(c)
	if before.Validate() != nil || after.Validate() != nil {
		return Config{}, Config{}, errors.New("invalid enrolled machines before or after a worker join")
	}
	return before, after, nil
}
