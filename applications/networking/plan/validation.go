package networkplan

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/api"
)

// Validate checks references and address reservations across all networks.
func (c Inputs) Validate(keys coreapi.KeySet) error {
	if c.Management != "" {
		if _, ok := c.Networks[c.Management]; !ok {
			return fmt.Errorf("Cluster.spec.network references unknown Network %s", c.Management)
		}
	} else if len(c.Networks) > 1 {
		return errors.New("set Cluster.spec.network to select the Kubernetes network")
	}
	return c.validateMembers(keys)
}

func (c Inputs) validateMembers(keys coreapi.KeySet) error {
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
	network := c.Management
	ep, _ := netip.ParseAddrPort(c.managementEndpoint().Endpoint)
	names := slices.Sorted(maps.Keys(c.Members))
	for _, name := range names {
		m := c.Members[name]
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
			ep, valid := parseEndpoint(m.Endpoint)
			if !valid {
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

func parseEndpoint(raw string) (netip.AddrPort, bool) {
	ep, err := netip.ParseAddrPort(raw)
	return ep, err == nil && TransportSource(ep.Addr().String()) && TunnelUDPPort(int(ep.Port())) &&
		ep.Port() != 4789 && ep.String() == raw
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

// Choose a stable default socket for client profiles and outbound peers.
// This preference conveys no authority to initialize or replace a member.
func (c Inputs) managementEndpoint() networkingapi.NetworkMember {
	var best networkingapi.NetworkMember
	var lowest netip.Addr
	for _, m := range c.Members {
		if m.Network != c.Management || m.Endpoint == "" || c.Machines[m.Machine].Role != "controlplane" {
			continue
		}
		if ip, err := netip.ParseAddr(m.Address); err == nil && (!lowest.IsValid() || ip.Less(lowest)) {
			best, lowest = m, ip
		}
	}
	return best
}
