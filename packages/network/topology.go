// Package network derives a WireGuard topology for each declared member.
package network

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/netip"
	"slices"

	"github.com/theking90000/chomage/packages/network/topology"
)

type View = topology.View
type Member = topology.Member
type Topology = topology.Topology
type Peer = topology.Peer

func privateSubnet(p netip.Prefix) bool {
	if !p.Addr().Is4() || p != p.Masked() || p.Bits() > 30 {
		return false
	}
	for _, block := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"} {
		b := netip.MustParsePrefix(block)
		if b.Bits() <= p.Bits() && b.Contains(p.Addr()) {
			return true
		}
	}
	return false
}

type routing struct {
	subnet  netip.Prefix
	members map[string]Member
	order   []string // Member names in numeric address order.
	relay   string
}

// Address ownership is also needed before any peer keys are available.
func assignments(subnet string, members map[string]Member) (netip.Prefix, map[netip.Addr]string, error) {
	pool, err := netip.ParsePrefix(subnet)
	if err != nil || !privateSubnet(pool) || pool.String() != subnet {
		return netip.Prefix{}, nil, errors.New("expected a canonical private IPv4 subnet with usable hosts")
	}
	addresses := map[netip.Addr]string{}
	for _, name := range slices.Sorted(maps.Keys(members)) {
		m := members[name]
		ip, err := netip.ParseAddr(m.Address)
		if err != nil || !pool.Contains(ip) || ip == pool.Addr() || !pool.Contains(ip.Next()) {
			return netip.Prefix{}, nil, fmt.Errorf("%s: unusable address in %s", name, subnet)
		}
		if other, ok := addresses[ip]; ok {
			return netip.Prefix{}, nil, fmt.Errorf("%s and %s share address %s", other, name, ip)
		}
		addresses[ip] = name
	}
	return pool, addresses, nil
}

// Validate the entire network before deriving even one member's view.
func plan(subnet string, members map[string]Member) (routing, error) {
	pool, addresses, err := assignments(subnet, members)
	if err != nil {
		return routing{}, err
	}
	keys, endpoints := map[string]string{}, map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(members)) {
		m := members[name]
		if other, ok := keys[m.PublicKey]; ok {
			return routing{}, fmt.Errorf("%s and %s share a WireGuard public key", other, name)
		}
		keys[m.PublicKey] = name
		if m.Endpoint == "" {
			if m.Relay {
				return routing{}, fmt.Errorf("%s: a relay needs an endpoint", name)
			}
			continue
		}
		ep, err := netip.ParseAddrPort(m.Endpoint)
		if err != nil || !ep.Addr().Is4() || !ep.Addr().IsGlobalUnicast() || ep.Port() == 0 ||
			ep.String() != m.Endpoint || pool.Contains(ep.Addr()) {
			return routing{}, fmt.Errorf("%s: expected an IPv4 endpoint outside %s with a nonzero port", name, subnet)
		}
		if other, ok := endpoints[m.Endpoint]; ok {
			return routing{}, fmt.Errorf("%s and %s share endpoint %s", other, name, m.Endpoint)
		}
		endpoints[m.Endpoint] = name
	}

	r := routing{subnet: pool, members: members}
	for _, addr := range slices.SortedFunc(maps.Keys(addresses), netip.Addr.Compare) {
		name := addresses[addr]
		r.order = append(r.order, name)
		if members[name].Relay && r.relay == "" {
			r.relay = name
		}
	}
	if len(members)-len(endpoints) > 1 && r.relay == "" {
		return routing{}, errors.New("two outbound-only members need a relay with an endpoint")
	}
	return r, nil
}

// Assign each remote /32 exactly once. Two outbound-only members route
// through the same relay. Either end having an endpoint makes a pair direct.
func (r routing) topology(name string) Topology {
	local := r.members[name]
	routes := map[string][]string{}
	for _, dst := range r.order {
		if dst == name {
			continue
		}
		peer := dst
		if local.Endpoint == "" && r.members[dst].Endpoint == "" {
			peer = r.relay
		}
		slog.Debug("Selected WireGuard peer", "network", local.Network, "member", name, "destination", dst, "via", peer)
		routes[peer] = append(routes[peer], r.members[dst].Address+"/32")
	}

	view := Topology{Address: local.Address + "/32", Peers: []Peer{}}
	for _, next := range r.order {
		if ips := routes[next]; len(ips) != 0 {
			m := r.members[next]
			view.Peers = append(view.Peers, Peer{PublicKey: m.PublicKey, Endpoint: m.Endpoint, AllowedIPs: ips})
		}
	}
	return view
}
