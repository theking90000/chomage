package intent

import (
	"errors"
	"maps"
)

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

// Enrolled omits waiting worker declarations from the installation view.
// The active target and its checkpoint are retained. Git and the encrypted
// authority always use the complete inventory.
func (c Config) Enrolled() Config {
	inventory := c.Machines
	c.Machines = maps.Clone(inventory)
	for name := range inventory {
		if c.waiting(name) {
			delete(c.Machines, name)
		}
	}
	return c
}

func (c Config) validateTarget() error {
	t := c.Cluster.Trust
	name := c.InstallTarget()
	m, ok := c.Machines[name]
	if !ok {
		return errors.New("Cluster has a pending installation but its Machine is missing, restore the matching Machine, Cluster and Key resources together from Git")
	}
	if m.Provisioning == nil || m.Hostname == "" || m.NeedsDiscovery() {
		return errors.New("pending installation needs the original enrolled Machine with its verified identity, restore it from the matching Git revision")
	}
	if t.Joining == "" {
		if t.SystemUID != "" || len(c.Enrolled().Machines) != 1 || m.Role != "controlplane" {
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
		if p.User != "" && p.User != actual.Provisioning.User || p.HostKey != "" || p.Link != "" || p.AdminIPv4 != "" {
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
	case Prepared, Booting:
		expected := Booting
		if t.Pending == Booting {
			expected = Installing
		}
		t.Pending = expected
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

// JoinNetworks derives the two exact sets of participants in an approved
// change. These views are for rendering and checking live evidence only.
// They intentionally exclude unrelated waiting declarations. Never write
// either view back to Git in place of the full authenticated checkpoint.
func (c Config) JoinNetworks() (before, after Config, err error) {
	name := c.Cluster.Trust.Joining
	if name == "" || c.ValidateCredentials() != nil {
		return Config{}, Config{}, errors.New("expected an authenticated worker checkpoint")
	}
	after = c.Enrolled()
	after.Cluster.Trust.Joining, after.Cluster.Trust.Pending = "", ""
	before = after
	before.Machines = maps.Clone(after.Machines)
	delete(before.Machines, name)
	tunnel := *after.Tunnel
	tunnel.Peers = maps.Clone(tunnel.Peers)
	delete(tunnel.Peers, name)
	before.Tunnel = &tunnel
	if before.Validate() != nil || after.Validate() != nil {
		return Config{}, Config{}, errors.New("invalid enrolled machines before or after a worker join")
	}
	return before, after, nil
}
