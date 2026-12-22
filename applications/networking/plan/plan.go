// Package networkplan resolves declared WireGuard networks for bootstrap and the Network controller.
package networkplan

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/api"
)

// Inputs contains the declarations relevant to a network, with cluster
// roles already bound. The controller reads only the referenced machines.
type Inputs struct {
	Management string
	Networks   map[string]networkingapi.Network
	Members    map[string]networkingapi.NetworkMember
	Machines   map[string]coreapi.Machine
}

// Plan contains no private keys. Both readers resolve exactly the
// referenced documents, independent of file order or Kubernetes events.
type Plan struct {
	Members     Topology
	Managed     bool // At least one peer has a cluster role.
	Fingerprint string
}

var ErrDependency = errors.New("missing network dependency")

func (c Inputs) Plan(name string, keys coreapi.KeySet) (Plan, error) {
	var p Plan
	n, ok := c.Networks[name]
	if !ok {
		return p, fmt.Errorf("%w: Network %s", ErrDependency, name)
	}
	members := map[string]networkingapi.NetworkMember{}
	for id, m := range c.Members {
		if m.Network == name {
			m.Routes = slices.Sorted(slices.Values(m.Routes))
			members[id] = m
		}
	}
	local := c
	local.Networks = map[string]networkingapi.Network{name: n}
	local.Members = members
	// Bind verification to the exact inputs, including key rotations. The
	// controller can do this with encrypted Key objects and no age identity.
	h := sha256.New()
	enc := json.NewEncoder(h)
	enc.Encode(name)
	enc.Encode(n)
	enc.Encode(name == c.Management)
	p.Members = Topology{}
	for _, id := range slices.Sorted(maps.Keys(members)) {
		m := members[id]
		if m.Machine != "" {
			if _, ok := c.Machines[m.Machine]; !ok {
				return p, fmt.Errorf("%w: Machine %s", ErrDependency, m.Machine)
			}
		}
		key, ok := keys[m.Key]
		if !ok {
			return p, fmt.Errorf("%w: Key %s", ErrDependency, m.Key)
		}
		if _, err := key.Ciphertext(); err != nil {
			return p, fmt.Errorf("Key %s has invalid ciphertext", m.Key)
		}
		p.Members[m.Address] = m
		enc.Encode(id)
		enc.Encode(m)
		machine := c.Machines[m.Machine]
		p.Managed = p.Managed || machine.Role != ""
		enc.Encode(machine.Role)
		enc.Encode(key.Encrypted)
	}
	if err := local.validateMembers(keys); err != nil {
		return p, err
	}
	if _, err := p.Members.relay(); err != nil {
		return p, err
	}
	p.Fingerprint = fmt.Sprintf("sha256:%x", h.Sum(nil))
	return p, nil
}

// Topology indexes the active members of a single network by private address.
type Topology map[string]networkingapi.NetworkMember

// Both ends of an outbound-only pair must select the same next hop.
// A stable address breaks ties independently of file and map order.
func (m Topology) relay() (string, error) {
	outbound := 0
	for _, member := range m {
		if member.Endpoint == "" {
			if member.Relay {
				return "", errors.New("a WireGuard relay needs a reachable endpoint")
			}
			outbound++
		}
	}
	if len(m) == outbound {
		return "", fmt.Errorf("%w: expected a reachable WireGuard endpoint", ErrDependency)
	}
	relays := m.Relays()
	if outbound > 1 && len(relays) == 0 {
		return "", errors.New("two outbound-only members need a reachable NetworkMember with relay enabled")
	}
	if len(relays) == 0 {
		return "", nil
	}
	return relays[0], nil
}

// Relays lists authorized next hops in the same order on every peer.
func (m Topology) Relays() []string {
	var relays []string
	for ip, member := range m {
		if addr, err := netip.ParseAddr(ip); err == nil && addr.Is4() && member.Relay && member.Endpoint != "" {
			relays = append(relays, ip)
		}
	}
	slices.SortFunc(relays, func(a, b string) int {
		return netip.MustParseAddr(a).Compare(netip.MustParseAddr(b))
	})
	return relays
}

type Link struct {
	Peer       networkingapi.NetworkMember
	AllowedIPs []string
}

// Links assigns each destination to exactly one peer. A single advertised
// endpoint suffices for a direct, bidirectional WireGuard connection.
func (m Topology) Links(local string) ([]Link, error) {
	return m.LinksVia(local, "")
}

// LinksVia can move only indirect destinations to an authorized relay.
// A listener always talks directly, including to outbound peers.
func (m Topology) LinksVia(local, selected string) ([]Link, error) {
	own, ok := m[local]
	if !ok {
		return nil, errors.New("missing local WireGuard member")
	}
	// A listener needs no relay, even while other machines are joining.
	var relay string
	if own.Endpoint == "" {
		var err error
		relay, err = m.relay()
		if err != nil {
			return nil, err
		}
	}
	if selected != "" {
		if !slices.Contains(m.Relays(), selected) {
			return nil, errors.New("unapproved WireGuard relay")
		}
		relay = selected
	}
	routes := map[string][]string{}
	for _, ip := range slices.Sorted(maps.Keys(m)) {
		if ip == local {
			continue
		}
		next := ip
		if own.Endpoint == "" && m[ip].Endpoint == "" {
			next = relay
		}
		routes[next] = append(routes[next], ip+"/32")
		routes[next] = append(routes[next], m[ip].Routes...)
	}
	var links []Link
	for _, ip := range slices.Sorted(maps.Keys(routes)) {
		slices.Sort(routes[ip])
		links = append(links, Link{Peer: m[ip], AllowedIPs: routes[ip]})
	}
	return links, nil
}
