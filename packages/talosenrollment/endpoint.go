package talosenrollment

import (
	"context"
	"errors"
	"net/netip"

	"github.com/theking90000/chomage/packages/resources"
)

// TalosAPI pairs a control plane's WireGuard IP with its TalosConfiguration.
type TalosAPI struct {
	Cluster, Configuration string
	Address                netip.Addr
}

// TalosEndpoint selects the lowest declared control-plane IP offline, even
// before the cluster has a KubernetesConfiguration.
func TalosEndpoint(ctx context.Context) (TalosAPI, error) {
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return TalosAPI{}, err
	}
	all, err := inventory(ctx, api)
	if err != nil {
		return TalosAPI{}, err
	}
	var route TalosAPI
	for _, r := range all {
		if r.unresolved != "" {
			return TalosAPI{}, errors.New(r.unresolved)
		}
		if r.conflict || !r.validReferences() {
			return TalosAPI{}, blocked("invalid or conflicting TalosEnrollment/%s", r.name)
		}
		if route.Cluster != "" && route.Cluster != r.selection.Cluster {
			return TalosAPI{}, errors.New("ambiguous Talos cluster in enrollment inventory")
		}
		route.Cluster = r.selection.Cluster
	}
	if route.Cluster == "" {
		return TalosAPI{}, errors.New("no declared Talos control plane")
	}
	_, from, err := all.management(ctx, route.Cluster)
	if err != nil {
		return TalosAPI{}, err
	}
	for _, r := range all {
		if r.selection.Type != "controlplane" {
			continue
		}
		if _, _, err := readMachine(ctx, api, r.Machine); err != nil {
			return TalosAPI{}, err
		}
		node, err := member(ctx, r.Network.Member)
		if err != nil {
			return TalosAPI{}, err
		}
		if err := checkRoute(from, node); err != nil {
			return TalosAPI{}, err
		}
		ip, err := netip.ParseAddr(node.Address)
		if err != nil || !ip.Is4() || !from.Subnet.Contains(ip) {
			return TalosAPI{}, blocked("invalid address on NetworkMember/%s", r.Network.Member)
		}
		if !route.Address.IsValid() || ip.Less(route.Address) {
			route.Address, route.Configuration = ip, r.Configuration
		}
	}
	if !route.Address.IsValid() {
		return TalosAPI{}, errors.New("no declared Talos control plane")
	}
	return route, ctx.Err()
}
