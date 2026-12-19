package intent

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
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
func (c Config) Bootstrap(public map[string]string) (Config, error) {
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
	t := &Tunnel{Name: network, Hub: plane, Subnet: c.Networks[network].Subnet, Peers: map[string]TunnelPeer{}}
	for _, name := range slices.Sorted(maps.Keys(c.NetworkMembers)) {
		m := c.NetworkMembers[name]
		if m.Network != network {
			continue
		}
		if _, ok := c.Machines[m.Machine]; !ok {
			return Config{}, fmt.Errorf("bootstrap cannot configure external member %s on the management network yet", name)
		}
		if m.Machine == plane {
			if m.Endpoint == "" || len(c.Machines) > 2 && !m.Relay {
				return Config{}, errors.New("bootstrap needs a reachable control plane and explicit relay permission for forwarding between workers")
			}
			t.Endpoint = m.Endpoint
		} else if m.Endpoint != "" || m.Relay {
			return Config{}, errors.New("bootstrap does not yet support multiple endpoints or worker relays")
		}
		t.Peers[m.Machine] = TunnelPeer{Address: m.Address, PublicKey: public[m.Key]}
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
