package talosenrollment

import (
	"context"
	"errors"
	"net/netip"
	"slices"

	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/packages/kubernetes/config"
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

// ErrNoKubernetes indicates an inventory without a cluster target.
var ErrNoKubernetes = errors.New("no enrollment selects a KubernetesConfiguration")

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

	var selected talos.ConfigurationSpec
	for _, r := range all {
		if r.unresolved != "" {
			return KubernetesAPI{}, errors.New(r.unresolved)
		}
		c := r.selection
		if c.Kubernetes == "" {
			continue
		}
		if selected.Cluster != "" && selected.Cluster != c.Cluster {
			return KubernetesAPI{}, errors.New("ambiguous Kubernetes cluster in enrollment inventory")
		}
		selected = c
	}
	if selected.Kubernetes == "" {
		return KubernetesAPI{}, ErrNoKubernetes
	}
	route := KubernetesAPI{Cluster: selected.Cluster, Configuration: selected.Kubernetes}
	route.AccessFrom, route.Source, err = all.management(ctx, selected.Cluster)
	if err != nil {
		return KubernetesAPI{}, err
	}
	peers, err := all.peers(ctx, api, route.AccessFrom, route.Source, selected)
	if err != nil {
		return KubernetesAPI{}, err
	}
	route.Addresses = peers.servers
	return route, nil
}

// Use the same routed, declared control planes for external clients, local
// API records and firewall decisions. A peer need not be online.
func (all requests) peers(ctx context.Context, api dynamic.Interface, source string, node network.View, local talos.ConfigurationSpec) (clusterIngress, error) {
	var a clusterIngress
	if local.Type != "controlplane" && local.Kubernetes == "" {
		return a, nil
	}
	a.roles = make(map[string]string)
	if local.Kubernetes != "" {
		a.kubernetes = make(map[string]string)
	}
	store, kube := local.Etcd, local.Kubernetes
	for _, r := range all {
		c := r.selection
		if r.unresolved != "" || !r.validReferences() {
			if local.Etcd != "" || local.Kubernetes != "" {
				return a, unknown("cannot classify TalosEnrollment/%s", r.name)
			}
			a.incomplete = true
			continue
		}
		if c.Cluster != local.Cluster {
			continue
		}
		if local.Etcd != "" || local.Kubernetes != "" {
			if r.conflict || c.Etcd != "" && store != "" && store != c.Etcd ||
				c.Kubernetes != "" && kube != "" && kube != c.Kubernetes {
				return a, blocked("conflicting cluster declarations on TalosEnrollment/%s", r.name)
			}
			if c.Etcd != "" {
				store = c.Etcd
			}
			if c.Kubernetes != "" {
				kube = c.Kubernetes
			}
		}

		v := node
		if r.Network.Member != source {
			var err error
			v, err = member(ctx, r.Network.Member)
			if err == nil {
				err = checkRoute(node, v)
			}
			if err == nil {
				_, _, err = readMachine(ctx, api, r.Machine)
			}
			if err != nil || r.conflict {
				if err != nil && c.Type == "controlplane" && (c.Kubernetes != "" && local.Kubernetes != "" || c.Etcd != "" && local.Etcd != "") {
					return a, err
				}
				a.incomplete = true
				continue
			}
			a.roles[v.Topology.Address] = c.Type
		}
		if local.Kubernetes != "" && c.Kubernetes == local.Kubernetes {
			a.kubernetes[v.Topology.Address] = c.Type
			if c.Type == "controlplane" {
				ip, err := netip.ParseAddr(v.Address)
				if err != nil || !ip.Is4() || !node.Subnet.Contains(ip) {
					return a, blocked("invalid address on NetworkMember/%s", r.Network.Member)
				}
				a.servers = append(a.servers, ip)
			}
		}
	}
	if local.Kubernetes != "" && len(a.servers) == 0 {
		return a, blocked("no control plane enrollment selects KubernetesConfiguration/%s", local.Kubernetes)
	}
	slices.SortFunc(a.servers, netip.Addr.Compare)
	a.servers = slices.Compact(a.servers)
	return a, ctx.Err()
}

// KubeletAddress resolves a Kubernetes machine from the declarations alone.
// The in-cluster operator has no workstation-generated network status.
func KubeletAddress(ctx context.Context, name string) (netip.Addr, error) {
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return netip.Addr{}, err
	}
	all, err := inventory(ctx, api)
	if err != nil {
		return netip.Addr{}, err
	}
	var cluster, configuration, member string
	for _, r := range all {
		// All machine and member claims already count toward r.conflict.
		// A missing unrelated configuration cannot authorize this node.
		if r.Machine != name && r.missingConfiguration {
			continue
		}
		if r.unresolved != "" {
			return netip.Addr{}, errors.New(r.unresolved)
		}
		c := r.selection
		if c.Kubernetes == "" {
			continue
		}
		if cluster != "" && (cluster != c.Cluster || configuration != c.Kubernetes) {
			return netip.Addr{}, errors.New("ambiguous Kubernetes enrollment inventory")
		}
		cluster, configuration = c.Cluster, c.Kubernetes
		if r.Machine == name && !r.conflict && r.validReferences() {
			member = r.Network.Member
		}
	}
	if member == "" {
		return netip.Addr{}, errors.New("no unique Kubernetes enrollment for node")
	}
	if _, _, err := readMachine(ctx, api, name); err != nil {
		return netip.Addr{}, err
	}
	if _, _, err := config.Current(ctx, configuration); err != nil {
		return netip.Addr{}, err
	}
	management, err := talos.AccessFrom(ctx, cluster)
	if err != nil {
		return netip.Addr{}, err
	}
	return network.DeclaredAddress(ctx, management, member)
}
