package reconcile

import (
	"errors"
	"maps"

	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

// Members describes the machines which must already be healthy. During an
// approved peer update each existing host has exactly one expected network.
// Neither the joining machine nor a waiting declaration becomes a member.
type Members struct {
	current, desired instance.Config
	extended         map[string]bool
}

var errMembers = errors.New("expected a bound management network or a verified member network transition")

// NewMembers accepts a complete bound inventory or an authenticated member
// projection before installation. Only current members can be extended.
func NewMembers(c instance.Config, extended map[string]bool) (Members, error) {
	if c.Tunnel == nil {
		return Members{}, errMembers
	}
	switch c.Cluster.Trust.Pending {
	case "":
		if extended != nil || c.Validate() != nil {
			return Members{}, errMembers
		}
		return Members{current: c}, nil
	case instance.Prepared, instance.Installing:
		current, desired, err := c.JoinNetworks()
		if err != nil {
			return Members{}, errMembers
		}
		for name := range extended {
			if _, ok := current.Machines[name]; !ok {
				return Members{}, errMembers
			}
		}
		return Members{current: current, desired: desired, extended: maps.Clone(extended)}, nil
	default:
		return Members{}, errMembers
	}
}

// Current is the complete inventory to query and compare.
func (m Members) Current() instance.Config { return m.current }

// Expected selects the peer set for a single existing machine.
func (m Members) Expected(name string) instance.Config {
	if m.extended[name] {
		return m.desired
	}
	return m.current
}

// Previous selects the original network for checking a lagging status
// snapshot. The observer must prove the old peer set and report pending.
func (m Members) Previous(name string) Members {
	m.extended = maps.Clone(m.extended)
	delete(m.extended, name)
	return m
}

// Compare checks every machine and cluster invariant. Flux installation
// can follow machine enrollment, so its state is outside this check.
func (m Members) Compare(s State) Plan { return compare(m.current, s, &m) }

// Retain includes a declared member only on a host that already routes to
// it. It grants no membership or permission to contact the pending machine.
func (m *Members) Retain(host, worker string, declared *networkplan.ResolvedNetwork) error {
	if m.desired.Tunnel == nil {
		m.desired = m.current
		m.desired.Tunnel = m.current.Tunnel.WithPreparedPeer(worker, declared.Peers[worker])
		m.extended = map[string]bool{}
	}
	if _, ok := m.desired.Tunnel.Peers[worker]; !ok {
		return errors.New("conflicting prepared members, inspect WireGuard peers before joining")
	}
	m.extended[host] = true
	return nil
}
