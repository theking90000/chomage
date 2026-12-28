package talosenrollment

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"

	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/talos"
)

// KubernetesAPI is the declared route to this inventory's Kubernetes cluster.
// Addresses are WireGuard IPs. The view contains no private keys.
type KubernetesAPI struct {
	Cluster, Configuration string
	AccessFrom             string
	Source                 network.View
	Addresses              []netip.Addr
}

// KubernetesEndpoints derives the API servers without requiring the Talos
// signing key, live machines or a previously successful enrollment pass.
func KubernetesEndpoints(ctx context.Context) (KubernetesAPI, error) {
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return KubernetesAPI{}, errors.New("cannot open Resources client for Kubernetes endpoint lookup")
	}
	all, err := inventory(ctx, api)
	if err != nil {
		return KubernetesAPI{}, err
	}

	var route KubernetesAPI
	var store string
	for _, r := range all {
		if !r.validReferences() {
			return KubernetesAPI{}, fmt.Errorf("invalid references on TalosEnrollment/%s", r.name)
		}
		c, err := talos.LookupConfiguration(ctx, r.Configuration)
		if err != nil {
			return KubernetesAPI{}, err
		}
		if c.Kubernetes == "" {
			continue
		}
		if route.Cluster != "" && (route.Cluster != c.Cluster || route.Configuration != c.Kubernetes) {
			return KubernetesAPI{}, errors.New("ambiguous Kubernetes cluster or configuration in enrollment inventory")
		}
		route.Cluster, route.Configuration = c.Cluster, c.Kubernetes
		if c.Type != "controlplane" {
			continue
		}
		if r.conflict || store != "" && store != c.Etcd {
			return KubernetesAPI{}, fmt.Errorf("conflicting Kubernetes control plane on TalosEnrollment/%s", r.name)
		}
		if store == "" {
			store = c.Etcd
			route.AccessFrom, route.Source, err = all.management(ctx, c.Cluster)
			if err != nil {
				return KubernetesAPI{}, err
			}
		}
		if _, _, err := readMachine(ctx, api, r.Machine); err != nil {
			return KubernetesAPI{}, err
		}
		node, err := member(ctx, r.Network.Member)
		if err != nil {
			return KubernetesAPI{}, err
		}
		if err = checkRoute(route.Source, node); err != nil {
			return KubernetesAPI{}, fmt.Errorf("Kubernetes endpoint on Machine/%s: %w", r.Machine, err)
		}
		addr, err := netip.ParseAddr(node.Address)
		if err != nil || !addr.Is4() || !route.Source.Subnet.Contains(addr) {
			return KubernetesAPI{}, fmt.Errorf("invalid address on NetworkMember/%s", r.Network.Member)
		}
		route.Addresses = append(route.Addresses, addr)
	}
	if len(route.Addresses) == 0 {
		return KubernetesAPI{}, errors.New("no control plane enrollment selects a KubernetesConfiguration")
	}
	slices.SortFunc(route.Addresses, netip.Addr.Compare)
	return route, nil
}
