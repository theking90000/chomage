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
	Network  string   `yaml:"network"`
	Machine  string   `yaml:"machine,omitempty"`
	Address  string   `yaml:"address"`
	Endpoint string   `yaml:"endpoint,omitempty"`
	Key      string   `yaml:"key"`
	Relay    bool     `yaml:"relay,omitempty"`
	Routes   []string `yaml:"routes,omitempty" json:",omitempty"`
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
func (c Config) bind(keys KeySet) error {
	for _, name := range c.Names() {
		if c.Machines[name].Role != "" && len(c.ClusterMembers) > 0 {
			return fmt.Errorf("Machine %s specifies a role, move it to ClusterMember", name)
		}
	}
	if err := c.BindClusterMembers(); err != nil {
		return err
	}
	if c.Cluster.Network != "" {
		if _, ok := c.Networks[c.Cluster.Network]; !ok {
			return fmt.Errorf("Cluster.spec.network references unknown Network %s", c.Cluster.Network)
		}
	} else if len(c.Networks) > 1 {
		return errors.New("set Cluster.spec.network to select the Kubernetes network")
	}
	return c.validateNetworks(keys)
}

// BindClusterMembers assigns the declared roles to a fresh Machine inventory.
// Network observers can limit both collections to the referenced machines.
func (c Config) BindClusterMembers() error {
	// Validation errors become Network condition messages. Pick the same
	// conflicting declaration on every reconciliation.
	for _, name := range slices.Sorted(maps.Keys(c.ClusterMembers)) {
		member := c.ClusterMembers[name]
		m, ok := c.Machines[member.Machine]
		if !ok || member.Cluster != c.Cluster.Name || m.Role != "" || member.Role != "controlplane" && member.Role != "worker" {
			return fmt.Errorf("ClusterMember %s needs an existing cluster, a unique machine and role controlplane or worker", name)
		}
		m.Role = member.Role
		c.Machines[member.Machine] = m
	}
	return nil
}

func (c Config) validateNetworks(keys KeySet) error {
	pools := map[string]netip.Prefix{}
	type reservation struct {
		prefix netip.Prefix
		owner  string
	}
	var used []reservation
	reserve := func(p netip.Prefix, owner string) error {
		for _, prior := range used {
			if p.Overlaps(prior.prefix) {
				return fmt.Errorf("%s prefix %s overlaps %s prefix %s", owner, p, prior.owner, prior.prefix)
			}
		}
		used = append(used, reservation{p, owner})
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(c.Networks)) {
		n := c.Networks[name]
		p, err := parseSubnet(n.Subnet)
		if err != nil {
			return fmt.Errorf("Network %s needs a private IPv4 subnet outside pod and service ranges", name)
		}
		if err := reserve(p, "Network "+name); err != nil {
			return err
		}
		pools[name] = p
	}
	keysUsed := map[string]bool{}
	addresses := map[[2]string]bool{}
	machines := map[[2]string]bool{}
	endpoints := map[string]bool{}
	ports := map[string]bool{}
	network := c.managementNetwork()
	ep, _ := netip.ParseAddrPort(c.managementEndpoint(network).Endpoint)
	names := slices.Sorted(maps.Keys(c.NetworkMembers))
	for _, name := range names {
		m := c.NetworkMembers[name]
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
		for _, route := range m.Routes {
			p, err := netip.ParsePrefix(route)
			if err != nil || !RoutedPrefix(p) || p.String() != route {
				return fmt.Errorf("NetworkMember %s needs canonical private IPv4 routes outside Kubernetes ranges", name)
			}
			if err := reserve(p, "NetworkMember "+name); err != nil {
				return err
			}
		}
		if m.Relay && m.Endpoint == "" {
			return fmt.Errorf("NetworkMember %s needs an endpoint to relay", name)
		}
		var port uint16
		if m.Endpoint != "" {
			ep, err := netip.ParseAddrPort(m.Endpoint)
			if err != nil || !TransportSource(ep.Addr().String()) || !TunnelUDPPort(int(ep.Port())) || ep.Port() == 4789 || ep.String() != m.Endpoint {
				return fmt.Errorf("NetworkMember %s needs a public IPv4:UDP-port endpoint", name)
			}
			port = ep.Port()
		} else if m.Network == network {
			port = ep.Port()
		}
		if m.Machine != "" && port != 0 {
			socket := fmt.Sprintf("%s:%d", m.Machine, port)
			if ports[socket] {
				return fmt.Errorf("Machine %s needs distinct WireGuard UDP ports", m.Machine)
			}
			ports[socket] = true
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

// RoutedPrefix accepts whole private IPv4 ranges, including host routes.
func RoutedPrefix(p netip.Prefix) bool {
	if !p.IsValid() || !p.Addr().Is4() || p != p.Masked() || p.Overlaps(clusterPods) || p.Overlaps(clusterServices) {
		return false
	}
	for _, s := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"} {
		block := netip.MustParsePrefix(s)
		if block.Bits() <= p.Bits() && block.Contains(p.Addr()) {
			return true
		}
	}
	return false
}

func (c Config) managementNetwork() string {
	if c.Cluster.Network == "" && len(c.Networks) == 1 {
		for id := range c.Networks {
			return id
		}
	}
	return c.Cluster.Network
}

// Choose a stable default socket for client profiles and outbound peers.
// This preference conveys no authority to initialize or replace a member.
func (c Config) managementEndpoint(network string) NetworkMember {
	var best NetworkMember
	var lowest netip.Addr
	for _, m := range c.NetworkMembers {
		if m.Network != network || m.Endpoint == "" || c.Machines[m.Machine].Role != "controlplane" {
			continue
		}
		if ip, err := netip.ParseAddr(m.Address); err == nil && (!lowest.IsValid() || ip.Less(lowest)) {
			best, lowest = m, ip
		}
	}
	return best
}

// Only the selected network supplies Kubernetes addresses and recovery access.
func (c Config) Bootstrap(public map[string]string, keys KeySet) (Config, error) {
	all := c
	c = Installation{Machines: all.Machines}.View(all)
	maps.DeleteFunc(c.Machines, func(_ string, m Machine) bool { return m.Role == "" })
	c.declaredMachines = all.Machines
	if len(c.ControlPlanes()) == 0 {
		return Config{}, errors.New("bootstrap requires at least one control plane")
	}
	network := c.managementNetwork()
	if network == "" {
		return Config{}, errors.New("private bootstrap requires a Network selected by Cluster.spec.network")
	}
	active := map[string]bool{network: true}
	for _, m := range c.NetworkMembers {
		if _, ok := c.Machines[m.Machine]; ok {
			active[m.Network] = true
		}
	}
	c.Additional = map[string]*ResolvedNetwork{}
	for id := range active {
		plan, err := all.PlanNetwork(id, keys)
		if err != nil {
			return Config{}, fmt.Errorf("Network %s, %w", id, err)
		}
		t := &ResolvedNetwork{Name: id, Subnet: c.Networks[id].Subnet, Members: plan.Members, Peers: map[string]WireGuardPeer{}, External: map[string]string{}}
		for _, m := range plan.Members {
			key := public[m.Key]
			if !TunnelKey(key) {
				return Config{}, fmt.Errorf("invalid WireGuard key for %s", m.Key)
			}
			if _, managed := c.Machines[m.Machine]; !managed {
				t.External[m.Address] = key
				continue
			}
			t.Peers[m.Machine] = WireGuardPeer{Address: m.Address, PublicKey: key}
		}
		if id == network {
			preferred := c.managementEndpoint(network)
			t.Hub, t.Endpoint = preferred.Machine, preferred.Endpoint
			t.ControlPlanes = map[string]bool{}
			for _, name := range c.ControlPlanes() {
				t.ControlPlanes[name] = true
			}
			c.Tunnel = t
		} else {
			c.Additional[id] = t
		}
	}
	t := c.Tunnel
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
	t.Operator = &WireGuardPeer{Address: address, PublicKey: public["recovery-wireguard"]}
	if err := t.validate(c, true); err != nil {
		return Config{}, err
	}
	return c, nil
}
