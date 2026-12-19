package main

import (
	"context"
	"errors"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"

	"github.com/theking90000/chomage/configuration/intent"
)

type networkController struct{ client.Client }

func specString(o client.Object, field string) string {
	v, _, _ := unstructured.NestedString(o.(*object).Object, "spec", field)
	return v
}

func setupNetwork(ctx context.Context, mgr ctrl.Manager) error {
	n := networkController{mgr.GetClient()}
	for _, field := range []string{"network", "machine", "key"} {
		if err := mgr.GetFieldIndexer().IndexField(ctx, resource("NetworkMember"), field, func(o client.Object) []string {
			if value := specString(o, field); value != "" {
				return []string{value}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return ctrl.NewControllerManagedBy(mgr).Named("network").For(resource("Network")).
		Watches(resource("NetworkMember"), handler.EnqueueRequestsFromMapFunc(func(_ context.Context, o client.Object) []ctrl.Request { return networkOf(o) })).
		Watches(resource("Cluster"), handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, o client.Object) []ctrl.Request {
			return requestsFor(ctx, n.Client, "Network", o.GetNamespace())
		})).
		Watches(resource("ClusterMember"), handler.EnqueueRequestsFromMapFunc(n.referencing("machine"))).
		Watches(resource("Machine"), handler.EnqueueRequestsFromMapFunc(n.referencing("machine"))).
		Watches(resource("Key"), handler.EnqueueRequestsFromMapFunc(n.referencing("key"))).
		Complete(runOnce(n.reconcile))
}

func networkOf(o client.Object) []ctrl.Request {
	name := specString(o, "network")
	if name == "" {
		return nil
	}
	return []ctrl.Request{{NamespacedName: client.ObjectKey{Namespace: o.GetNamespace(), Name: name}}}
}

func (n networkController) members(ctx context.Context, ns, field, value string) ([]object, error) {
	var result unstructured.UnstructuredList
	result.SetAPIVersion(intent.LocalAPIVersion)
	result.SetKind("NetworkMemberList")
	err := n.List(ctx, &result, client.InNamespace(ns), client.MatchingFields{field: value})
	return result.Items, err
}

func (n networkController) referencing(field string) handler.MapFunc {
	return func(ctx context.Context, dep client.Object) []ctrl.Request {
		name := dep.GetName()
		if dep.GetObjectKind().GroupVersionKind().Kind == "ClusterMember" {
			name = specString(dep, "machine")
		}
		members, err := n.members(ctx, dep.GetNamespace(), field, name)
		if err != nil {
			ctrl.LoggerFrom(ctx).Error(errors.New("index lookup failed"), "NetworkMember lookup will retry on resync")
			return nil
		}
		var result []ctrl.Request
		for i := range members {
			result = append(result, networkOf(&members[i])...)
		}
		return result
	}
}

// All reads are from the namespace-scoped cache. Only bootstrap can observe
// the authenticated Talos interface. Never claim a live handshake from a CR.
func (n networkController) reconcile(ctx context.Context, key client.ObjectKey) error {
	net := resource("Network")
	if err := n.Get(ctx, key, net); err != nil {
		return diagnostic("read-network", client.IgnoreNotFound(err))
	}
	if net.GetDeletionTimestamp() != nil {
		return nil
	}
	members, err := n.members(ctx, key.Namespace, "network", key.Name)
	if err != nil {
		return diagnostic("list-networkmembers", err)
	}
	c := intent.Config{Networks: map[string]intent.Network{key.Name: {Subnet: specString(net, "subnet")}}, Machines: map[string]intent.Machine{}, NetworkMembers: map[string]intent.NetworkMember{}}
	keys := intent.KeySet{}
	for i := range members {
		o := &members[i]
		if o.GetDeletionTimestamp() != nil {
			continue
		}
		relay, _, _ := unstructured.NestedBool(o.Object, "spec", "relay")
		m := intent.NetworkMember{Network: key.Name, Machine: specString(o, "machine"), Key: specString(o, "key"), Address: specString(o, "address"), Endpoint: specString(o, "endpoint"), Relay: relay}
		m.Routes, _, err = unstructured.NestedStringSlice(o.Object, "spec", "routes")
		if err != nil {
			return err
		}
		c.NetworkMembers[o.GetName()] = m
		for kind, name := range map[string]string{"Machine": m.Machine, "Key": m.Key} {
			if name == "" {
				continue
			}
			dep := resource(kind)
			if err := n.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: name}, dep); err != nil {
				if client.IgnoreNotFound(err) != nil {
					return diagnostic("read-network-dependency", err)
				}
				continue
			}
			if dep.GetDeletionTimestamp() != nil {
				continue
			}
			if kind == "Machine" {
				c.Machines[name] = intent.Machine{Address: specString(dep, "address")}
			} else {
				keys[name] = intent.Key{Type: specString(dep, "type"), Encrypted: specString(dep, "encrypted")}
			}
		}
	}
	// A standalone Machine is an external peer until a ClusterMember
	// assigns it a role. Resolve only memberships relevant to this network.
	if len(c.Machines) > 0 {
		cluster, err := instanceCluster(ctx, n.Client, key.Namespace)
		if err != nil {
			return err
		}
		if cluster == nil {
			return ready(ctx, n.Client, net, "Unknown", "DependencyNotReady", "Expected one active Cluster")
		}
		c.Cluster.Name = cluster.GetName()
		c.ClusterMembers = map[string]intent.ClusterMember{}
		var roles unstructured.UnstructuredList
		roles.SetGroupVersionKind(resource("ClusterMemberList").GroupVersionKind())
		if err := n.List(ctx, &roles, client.InNamespace(key.Namespace)); err != nil {
			return diagnostic("list-clustermembers", err)
		}
		for i := range roles.Items {
			o := &roles.Items[i]
			machine := specString(o, "machine")
			if _, ok := c.Machines[machine]; ok && o.GetDeletionTimestamp() == nil {
				c.ClusterMembers[o.GetName()] = intent.ClusterMember{Machine: machine, Cluster: specString(o, "cluster"), Role: specString(o, "role")}
			}
		}
		if err := c.BindClusterMembers(); err != nil {
			return ready(ctx, n.Client, net, "False", "InvalidMembership", err.Error())
		}
	}
	plan, err := c.PlanNetwork(key.Name, keys)
	if errors.Is(err, intent.ErrNetworkDependency) {
		return ready(ctx, n.Client, net, "Unknown", "DependencyNotReady", err.Error())
	}
	if err != nil {
		return ready(ctx, n.Client, net, "False", "InvalidNetwork", err.Error())
	}
	if !plan.Managed {
		return ready(ctx, n.Client, net, "Unknown", "NoManagedMembers", "No declared cluster machine participates. External peers are verified by their owners")
	}
	verified, _, _ := unstructured.NestedString(net.Object, "status", "verifiedPlan")
	if verified != plan.Fingerprint {
		return ready(ctx, n.Client, net, "Unknown", "BootstrapRequired", "Run chomage to reconcile and verify the WireGuard peers")
	}
	return ready(ctx, n.Client, net, "True", "VerifiedByBootstrap", "The last Talos verification matches the declared network")
}
