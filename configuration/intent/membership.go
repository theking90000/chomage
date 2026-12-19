package intent

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
)

type Network struct {
	Subnet string `yaml:"subnet"`
}
type NetworkMember struct {
	Network  string `yaml:"network"`
	Machine  string `yaml:"machine,omitempty"`
	Address  string `yaml:"address"`
	Endpoint string `yaml:"endpoint,omitempty"`
	Key      string `yaml:"key"`
	Relay    bool   `yaml:"relay,omitempty"`
}
type ClusterMember struct {
	Machine string `yaml:"machine"`
	Cluster string `yaml:"cluster"`
	Role    string `yaml:"role"`
}

func decodeNamed[T any](r location, dst *map[string]T) error {
	var spec T
	if err := content(r, &spec); err != nil {
		return err
	}
	if *dst == nil {
		*dst = map[string]T{}
	}
	(*dst)[r.doc.Metadata.Name] = spec
	return nil
}

// Resolve references only after reading every document. A Machine alone
// never authorizes provisioning or grants membership in a network.
func (c Config) bind(keys KeySet, draft bool) error {
	for name, m := range c.Machines {
		if m.Role != "" && (draft && keys != nil || len(c.ClusterMembers) > 0) {
			return fmt.Errorf("Machine %s specifies a role, move it to ClusterMember", name)
		}
	}
	for name, member := range c.ClusterMembers {
		m, ok := c.Machines[member.Machine]
		if !ok || member.Cluster != c.Cluster.Name || m.Role != "" || member.Role != "controlplane" && member.Role != "worker" {
			return fmt.Errorf("ClusterMember %s needs an existing cluster, a unique machine and role controlplane or worker", name)
		}
		m.Role = member.Role
		c.Machines[member.Machine] = m
	}
	return c.validateNetworks(keys)
}

func (c Config) validateNetworks(keys KeySet) error {
	pools := map[string]netip.Prefix{}
	for name, n := range c.Networks {
		p, err := (Tunnel{Subnet: n.Subnet}).subnet()
		if err != nil {
			return fmt.Errorf("Network %s needs a private IPv4 subnet outside pod and service ranges", name)
		}
		pools[name] = p
	}
	keysUsed := map[string]bool{}
	addresses := map[[2]string]bool{}
	machines := map[[2]string]bool{}
	endpoints := map[string]bool{}
	for name, m := range c.NetworkMembers {
		p := pools[m.Network]
		ip, err := netip.ParseAddr(m.Address)
		if !p.IsValid() || err != nil || !p.Contains(ip) || ip == p.Addr() || !p.Contains(ip.Next()) || ip == highestHost(p) {
			return fmt.Errorf("NetworkMember %s needs an existing network and a usable address below the reserved recovery address", name)
		}
		if m.Key == "recovery-wireguard" || keys[m.Key].Type != "wireguard" {
			return fmt.Errorf("NetworkMember %s requires its own WireGuard Key", name)
		}
		if m.Machine != "" {
			if _, ok := c.Machines[m.Machine]; !ok {
				return fmt.Errorf("NetworkMember %s references an unknown machine", name)
			}
		}
		if m.Relay && m.Endpoint == "" {
			return fmt.Errorf("NetworkMember %s needs an endpoint to relay", name)
		}
		if m.Endpoint != "" {
			ep, err := netip.ParseAddrPort(m.Endpoint)
			if err != nil || !TransportSource(ep.Addr().String()) || !TunnelUDPPort(int(ep.Port())) || ep.Port() == 4789 || ep.String() != m.Endpoint {
				return fmt.Errorf("NetworkMember %s needs a public IPv4:UDP-port endpoint", name)
			}
		}
		address := [2]string{m.Network, m.Address}
		machine := [2]string{m.Network, m.Machine}
		if keysUsed[m.Key] || addresses[address] || m.Machine != "" && machines[machine] || m.Endpoint != "" && endpoints[m.Endpoint] {
			return fmt.Errorf("NetworkMember %s duplicates a key, address, machine membership or endpoint", name)
		}
		keysUsed[m.Key], addresses[address], machines[machine], endpoints[m.Endpoint] = true, true, true, true
	}
	return nil
}

// Bootstrap selects only cluster members. The native installer currently
// supports a single management network. Never downgrade a partial network
// declaration to public API access.
func (c Config) Bootstrap(public map[string]string, keys KeySet) (Config, error) {
	all := c
	c.Machines = maps.Clone(c.Machines)
	maps.DeleteFunc(c.Machines, func(_ string, m Machine) bool { return m.Role == "" })
	planes := c.ControlPlanes()
	if len(planes) != 1 {
		return Config{}, errors.New("bootstrap requires one ClusterMember with role controlplane")
	}
	plane := planes[0]
	var network string
	for _, m := range c.NetworkMembers {
		if _, ok := c.Machines[m.Machine]; !ok {
			continue
		}
		if network != "" && network != m.Network {
			return Config{}, errors.New("bootstrap supports one cluster network")
		}
		network = m.Network
	}
	if network == "" {
		return Config{}, errors.New("private bootstrap requires a NetworkMember for the control plane with a reachable WireGuard endpoint")
	}
	plan, err := all.PlanNetwork(network, keys)
	if err != nil {
		return Config{}, err
	}
	t := &Tunnel{Name: network, Hub: plane, Subnet: c.Networks[network].Subnet, Members: plan.Members, Peers: map[string]TunnelPeer{}, External: map[string]string{}}
	for _, m := range plan.Members {
		if m.Machine == plane {
			t.Endpoint = m.Endpoint
		}
		if _, managed := c.Machines[m.Machine]; !managed {
			t.External[m.Address] = public[m.Key]
			continue
		}
		t.Peers[m.Machine] = TunnelPeer{Address: m.Address, PublicKey: public[m.Key]}
	}
	if t.Endpoint == "" {
		return Config{}, errors.New("private recovery needs a reachable control plane endpoint")
	}
	if len(t.Peers) != len(c.Machines) {
		return Config{}, errors.New("each cluster member needs a management NetworkMember")
	}
	address, err := t.OperatorAddress()
	if err != nil {
		return Config{}, err
	}
	t.Operator = &TunnelPeer{Address: address, PublicKey: public["recovery-wireguard"]}
	c.Tunnel = t
	if err := t.validate(c, true); err != nil {
		return Config{}, err
	}
	return c, nil
}
