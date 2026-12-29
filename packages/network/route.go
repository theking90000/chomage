package network

import (
	"context"
	"errors"
	"net/netip"
	"slices"

	"github.com/theking90000/chomage/packages/resources"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// NextHop returns the unique published peer carrying the destination /32.
func NextHop(from, to View) (Peer, error) {
	if from.Network != to.Network || from.Revision != to.Revision || from.Subnet != to.Subnet {
		return Peer{}, ErrIncomplete
	}
	var hop Peer
	for _, p := range from.Topology.Peers {
		if slices.Contains(p.AllowedIPs, to.Address+"/32") {
			if hop.PublicKey != "" || p.PublicKey == "" {
				return Peer{}, ErrIncomplete
			}
			hop = p
		}
	}
	if hop.PublicKey == "" {
		return Peer{}, ErrIncomplete
	}
	return hop, nil
}

// RelayMember identifies an indirect hop using the same publication, without
// repeating the routing policy or assuming every endpoint is a relay.
func RelayMember(ctx context.Context, from, to View) (string, error) {
	hop, err := NextHop(from, to)
	if err != nil || hop.PublicKey == to.PublicKey {
		return "", err
	}
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return "", err
	}
	groups, err := observe(ctx, api)
	if err != nil {
		return "", err
	}
	g := groups[from.Network]
	if g == nil || g.network == nil {
		return "", ErrIncomplete
	}
	for name, m := range g.members {
		key, _, _ := unstructured.NestedString(m.Object, "status", "publicKey")
		if key != hop.PublicKey {
			continue
		}
		v, err := g.current(name)
		if err != nil || v.Revision != from.Revision || !v.Relay || v.Endpoint == "" || v.Endpoint != hop.Endpoint {
			return "", ErrIncomplete
		}
		return name, nil
	}
	return "", ErrIncomplete
}

// sparePair selects unused host addresses from a relay's complete set of
// routes. Callers must serialize leases and reject changes to the view.
func sparePair(relay View) ([2]netip.Addr, error) {
	var pair [2]netip.Addr
	if !relay.Relay || !privateSubnet(relay.Subnet) {
		return pair, ErrIncomplete
	}
	used := map[string]bool{relay.Address + "/32": true}
	for _, p := range relay.Topology.Peers {
		for _, ip := range p.AllowedIPs {
			used[ip] = true
		}
	}
	i := 0
	for ip := relay.Subnet.Masked().Addr().Next(); relay.Subnet.Contains(ip.Next()); ip = ip.Next() {
		if !used[ip.String()+"/32"] {
			pair[i] = ip
			i++
			if i == 2 {
				return pair, nil
			}
		}
	}
	return pair, errors.New("relay requires two unused addresses in the WireGuard subnet")
}

// RelayPair derives two isolated outbound views and the matching peers to
// add temporarily to the relay. The caller owns the keys and their lifetime.
type RelayPair struct {
	From, To View
	Peers    [2]Peer
}

func NewRelayPair(relay View, fromKey, toKey string) (RelayPair, error) {
	if relay.Endpoint == "" || fromKey == "" || toKey == "" || fromKey == toKey || fromKey == relay.PublicKey || toKey == relay.PublicKey {
		return RelayPair{}, ErrIncomplete
	}
	addrs, err := sparePair(relay)
	if err != nil {
		return RelayPair{}, err
	}
	view := func(i int, key string) View {
		hop := Peer{PublicKey: relay.PublicKey, Endpoint: relay.Endpoint, AllowedIPs: []string{addrs[1-i].String() + "/32"}}
		return View{
			Subnet:   relay.Subnet,
			Member:   Member{Address: addrs[i].String(), PublicKey: key},
			Topology: Topology{Address: addrs[i].String() + "/32", Peers: []Peer{hop}},
		}
	}
	pair := RelayPair{From: view(0, fromKey), To: view(1, toKey)}
	for i, v := range []View{pair.From, pair.To} {
		pair.Peers[i] = Peer{PublicKey: v.PublicKey, AllowedIPs: []string{v.Topology.Address}}
	}
	return pair, nil
}
