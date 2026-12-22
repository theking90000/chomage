package instance

import (
	"errors"
	"maps"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
)

// Installation is invocation-local evidence and the one operation being
// checked. View adapts it to the native clients without changing declarations.
type Installation struct {
	Machines                    map[string]coreapi.Machine
	SystemUID, Joining, Pending string
}

func (s Installation) View(c Config) Config {
	c.Machines = maps.Clone(s.Machines)
	c.Cluster.Trust.SystemUID, c.Cluster.Trust.Joining, c.Cluster.Trust.Pending = s.SystemUID, s.Joining, s.Pending
	if c.Tunnel != nil {
		t := *c.Tunnel
		t.Peers = maps.Clone(t.Peers)
		maps.DeleteFunc(t.Peers, func(name string, _ networkplan.WireGuardPeer) bool {
			_, present := s.Machines[name]
			return !present
		})
		c.Tunnel = &t
	}
	// Secondary VPNs and external peers are independent of node admission.
	return c
}

func (c Config) waiting(name string) bool {
	return c.Tunnel.Waiting(name, c.Machines[name])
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
	maps.DeleteFunc(nodes, func(n string, _ coreapi.Machine) bool { return c.waiting(n) })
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
	if !coreapi.UUID(t.SystemUID) || name != t.Joining || c.Tunnel == nil || name == c.Tunnel.Hub || t.Pending == StartingEtcd {
		return errors.New("member join needs a bound cluster and a distinct gateway and cannot initialize etcd")
	}
	if m.Role != "worker" && (m.Role != "controlplane" || !c.Tunnel.ControlPlanes[name] || !c.Tunnel.HasManagementPeer()) {
		return errors.New("joining a control plane requires a declared control plane and an existing recovery gateway")
	}
	return nil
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
