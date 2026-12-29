package network

import (
	"context"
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
