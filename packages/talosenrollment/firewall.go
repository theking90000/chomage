package talosenrollment

import (
	"context"
	"reflect"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/talos"
)

const (
	trustRule = "chomage-trustd"
	etcdRule  = "chomage-etcd"
	kubeRule  = "chomage-kube-api"
)

// Classify the other declared nodes by their individual tunnel addresses.
// A missing peer declaration grants no access. An incomplete read cannot
// establish withdrawal of an existing rule either.
type clusterIngress struct {
	roles      map[string]string
	incomplete bool
}

func (r request) clusterIngress(ctx context.Context, api dynamic.Interface, all requests, node network.View) (clusterIngress, error) {
	var access clusterIngress
	local, err := talos.LookupConfiguration(ctx, r.Configuration)
	if err != nil {
		return access, blocked("read TalosConfiguration/%s: %v", r.Configuration, err)
	}
	if local.Type != "controlplane" {
		if len(r.Network.KubernetesClients) > 0 {
			return access, blocked("kubernetesClients requires a control plane")
		}
		return access, nil
	}
	access.roles = make(map[string]string)
	for _, name := range r.Network.KubernetesClients {
		if len(validation.IsDNS1123Subdomain(name)) != 0 || name == r.Network.Member {
			return access, blocked("invalid Kubernetes client NetworkMember reference")
		}
		client, err := member(ctx, name)
		if err != nil {
			return access, err
		}
		if client.Network != node.Network {
			return access, blocked("Kubernetes client NetworkMember/%s belongs to a different network", name)
		}
		if client.Revision != node.Revision {
			return access, unknown("network publication changed during Kubernetes client lookup")
		}
		access.roles[client.Address+"/32"] = "client"
	}
	for _, other := range all {
		if other.name == r.name {
			continue
		}
		if other.conflict || other.sourceClaimed || !other.validReferences() {
			access.incomplete = true
			continue
		}
		peer, err := talos.LookupConfiguration(ctx, other.Configuration)
		if err != nil {
			access.incomplete = true
			continue
		}
		if peer.Cluster != local.Cluster {
			continue
		}
		v, err := member(ctx, other.Network.Member)
		if err != nil {
			access.incomplete = true
			continue
		}
		if v.Network != node.Network {
			continue
		}
		if v.Revision != node.Revision {
			return access, unknown("network publication changed during cluster ingress lookup")
		}
		if _, _, err := readMachine(ctx, api, other.Machine); err != nil {
			access.incomplete = true
			continue
		}
		// Nodes already have API access, even if also named as clients.
		access.roles[v.Address+"/32"] = peer.Type
	}
	return access, ctx.Err()
}

// Iterate the target's published /32s in their stable order. No peer can
// authorize an entire subnet, even when it carries routes for other nodes.
func (a clusterIngress) rules(role string, node network.View) documents {
	if role != "controlplane" {
		return nil
	}
	var nodes, control, api []any
	for _, peer := range node.Topology.Peers {
		for _, ip := range peer.AllowedIPs {
			source := object{"subnet": ip}
			switch a.roles[ip] {
			case "controlplane":
				control = append(control, source)
				fallthrough
			case "worker":
				nodes = append(nodes, source)
				fallthrough
			case "client":
				api = append(api, source)
			}
		}
	}
	var docs documents
	if len(nodes) > 0 {
		docs = append(docs, rule(trustRule, "tcp", nodes, 50001))
	}
	if len(control) > 0 {
		docs = append(docs, rule(etcdRule, "tcp", control, 2379, 2380))
	}
	if len(api) > 0 {
		docs = append(docs, rule(kubeRule, "tcp", api, 6443))
	}
	return docs
}

// Keep unrelated firewall rules, but do not claim a private port is
// restricted when another rule could also admit connections to it.
func overlapsClusterPorts(d object) bool {
	selector := child(d, "portSelector")
	if text(selector, "protocol") != "tcp" {
		return false
	}
	for _, p := range list(selector, "ports") {
		switch v := p.(type) {
		case int:
			if v == 50001 || v == 2379 || v == 2380 || v == 6443 {
				return true
			}
		case string:
			a, b, ok := strings.Cut(v, "-")
			lo, e1 := strconv.Atoi(a)
			hi, e2 := strconv.Atoi(b)
			if !ok || e1 != nil || e2 != nil {
				return true
			}
			for _, port := range []int{50001, 2379, 2380, 6443} {
				if lo <= port && port <= hi {
					return true
				}
			}
		default:
			return true
		}
	}
	return false
}

// Peer roles can change without altering any WireGuard routes. Reconcile
// the three named rules even when the network publication is unchanged.
func (a clusterIngress) reconcile(docs documents, role string, node network.View) (documents, bool, error) {
	want := a.rules(role, node)
	var kept documents
	changed := false
	for _, d := range docs {
		if text(d, "kind") != "NetworkRuleConfig" {
			kept = append(kept, d)
			continue
		}
		name := text(d, "name")
		switch name {
		case trustRule, etcdRule, kubeRule:
			next := want.find("NetworkRuleConfig", name)
			if !reflect.DeepEqual(d, next) {
				if a.incomplete {
					return nil, false, unknown("cannot change existing cluster ingress with incomplete peer declarations")
				}
				changed = true
			}
		default:
			if overlapsClusterPorts(d) {
				return nil, false, blocked("another firewall rule covers a managed cluster port")
			}
			kept = append(kept, d)
		}
	}
	for _, d := range want {
		if docs.find("NetworkRuleConfig", text(d, "name")) == nil {
			changed = true
		}
	}
	if !changed {
		return docs, false, nil
	}
	return append(kept, want...), true, nil
}
