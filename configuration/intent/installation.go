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
	if !ok || m.Provisioning == nil || m.Hostname == "" || m.NeedsDiscovery() {
		return errors.New("installation checkpoint needs an enrolled target")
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
