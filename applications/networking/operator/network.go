package main

import (
	"context"
	"errors"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

type networkController struct{ client.Client }

func main() { controller.Main("chomage-network", setupNetwork) }

func setupNetwork(ctx context.Context, mgr ctrl.Manager) error {
	n := networkController{mgr.GetClient()}
	for _, field := range []string{"network", "machine", "key"} {
		if err := mgr.GetFieldIndexer().IndexField(ctx, controller.Resource("NetworkMember"), field, func(o client.Object) []string {
			if value := controller.SpecString(o, field); value != "" {
				return []string{value}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return controller.Watch(ctx, mgr, "Network", n, map[string]handler.EventHandler{
		"NetworkMember": handler.EnqueueRequestsFromMapFunc(func(_ context.Context, o client.Object) []ctrl.Request { return networkOf(o) }),
		"Cluster": handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, o client.Object) []ctrl.Request {
			return controller.RequestsFor(ctx, n.Client, "Network", o.GetNamespace())
		}),
		"ClusterMember": handler.EnqueueRequestsFromMapFunc(n.referencing("machine")),
		"Machine":       handler.EnqueueRequestsFromMapFunc(n.referencing("machine")),
		"Key":           handler.EnqueueRequestsFromMapFunc(n.referencing("key")),
	})
}

func networkOf(o client.Object) []ctrl.Request {
	name := controller.SpecString(o, "network")
	if name == "" {
		return nil
	}
	return []ctrl.Request{{NamespacedName: client.ObjectKey{Namespace: o.GetNamespace(), Name: name}}}
}

func (n networkController) members(ctx context.Context, ns, field, value string) ([]unstructured.Unstructured, error) {
	var result unstructured.UnstructuredList
	result.SetGroupVersionKind(controller.Resource("NetworkMemberList").GroupVersionKind())
	err := n.List(ctx, &result, client.InNamespace(ns), client.MatchingFields{field: value})
	return result.Items, err
}

func (n networkController) referencing(field string) handler.MapFunc {
	return func(ctx context.Context, dep client.Object) []ctrl.Request {
		name := dep.GetName()
		if dep.GetObjectKind().GroupVersionKind().Kind == "ClusterMember" {
			name = controller.SpecString(dep, "machine")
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

func (n networkController) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	return ctrl.Result{}, controller.RunOnce(ctx, req, n.reconcile)
}

// All reads are from the namespace-scoped cache. Only bootstrap can observe
// the authenticated Talos interface. Never claim a live handshake from a CR.
func (n networkController) reconcile(ctx context.Context, key client.ObjectKey) error {
	net := controller.Resource("Network")
	if err := n.Get(ctx, key, net); err != nil {
		return controller.Diagnostic("read-network", client.IgnoreNotFound(err))
	}
	if net.GetDeletionTimestamp() != nil {
		return nil
	}
	readFailed := func(kind, operation string, err error) error {
		_ = controller.Ready(ctx, n.Client, net, "Unknown", "DependencyReadFailed", "Cannot read "+kind+" declarations. Retrying the topology check")
		return controller.Diagnostic(operation, err)
	}
	members, err := n.members(ctx, key.Namespace, "network", key.Name)
	if err != nil {
		return readFailed("NetworkMember", "list-networkmembers", err)
	}
	c := networkplan.Inputs{
		Networks: map[string]networkingapi.Network{key.Name: {Subnet: controller.SpecString(net, "subnet")}},
		Machines: map[string]coreapi.Machine{},
		Members:  map[string]networkingapi.NetworkMember{},
	}
	keys := coreapi.KeySet{}
	for i := range members {
		o := &members[i]
		if o.GetDeletionTimestamp() != nil {
			continue
		}
		relay, _, err := unstructured.NestedBool(o.Object, "spec", "relay")
		if err != nil {
			return controller.Ready(ctx, n.Client, net, "False", "InvalidNetwork", "Check the relay flag on NetworkMember/"+o.GetName())
		}
		m := networkingapi.NetworkMember{Network: key.Name, Machine: controller.SpecString(o, "machine"), Key: controller.SpecString(o, "key"), Address: controller.SpecString(o, "address"), Endpoint: controller.SpecString(o, "endpoint"), Relay: relay}
		m.Routes, _, err = unstructured.NestedStringSlice(o.Object, "spec", "routes")
		if err != nil {
			return controller.Ready(ctx, n.Client, net, "False", "InvalidNetwork", "Check the routes on NetworkMember/"+o.GetName())
		}
		c.Members[o.GetName()] = m
		for _, kind := range []string{"Machine", "Key"} {
			name := m.Machine
			if kind == "Key" {
				name = m.Key
			}
			if name == "" {
				continue
			}
			dep := controller.Resource(kind)
			if err := n.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: name}, dep); err != nil {
				if client.IgnoreNotFound(err) != nil {
					return readFailed(kind, "read-network-dependency", err)
				}
				continue
			}
			if dep.GetDeletionTimestamp() != nil {
				continue
			}
			if kind == "Machine" {
				c.Machines[name] = coreapi.Machine{}
			} else {
				keys[name] = coreapi.Key{Type: controller.SpecString(dep, "type"), Encrypted: controller.SpecString(dep, "encrypted")}
			}
		}
	}
	// A standalone Machine is an external peer until a ClusterMember
	// assigns it a role. Resolve only memberships relevant to this network.
	if len(c.Machines) > 0 {
		cluster, err := controller.InstanceCluster(ctx, n.Client, key.Namespace)
		if err != nil {
			return readFailed("Cluster", "list-clusters", err)
		}
		if cluster == nil {
			return controller.Ready(ctx, n.Client, net, "False", "DependencyNotReady", "Check that Flux applied exactly one active Cluster")
		}
		c.Management = controller.SpecString(cluster, "network")
		assignments := map[string]coreapi.ClusterMember{}
		var roles unstructured.UnstructuredList
		roles.SetGroupVersionKind(controller.Resource("ClusterMemberList").GroupVersionKind())
		if err := n.List(ctx, &roles, client.InNamespace(key.Namespace)); err != nil {
			return readFailed("ClusterMember", "list-clustermembers", err)
		}
		for i := range roles.Items {
			o := &roles.Items[i]
			machine := controller.SpecString(o, "machine")
			if _, ok := c.Machines[machine]; ok && o.GetDeletionTimestamp() == nil {
				assignments[o.GetName()] = coreapi.ClusterMember{Machine: machine, Role: controller.SpecString(o, "role")}
			}
		}
		if err := coreapi.BindClusterMembers(c.Machines, assignments); err != nil {
			return controller.Ready(ctx, n.Client, net, "False", "InvalidMembership", err.Error())
		}
	}
	plan, err := c.Plan(key.Name, keys)
	if errors.Is(err, networkplan.ErrDependency) {
		return controller.Ready(ctx, n.Client, net, "False", "DependencyNotReady", err.Error()+". Check the declarations and Flux sync")
	}
	if err != nil {
		return controller.Ready(ctx, n.Client, net, "False", "InvalidNetwork", err.Error())
	}
	if !plan.Managed {
		return controller.Ready(ctx, n.Client, net, "Unknown", "NoManagedMembers", "No declared cluster machine participates. External peers are verified by their owners")
	}
	verified, _, _ := unstructured.NestedString(net.Object, "status", "verifiedPlan")
	if verified != plan.Fingerprint {
		return controller.Ready(ctx, n.Client, net, "False", "BootstrapRequired", "Run chomage to reconcile and verify the WireGuard peers")
	}
	return controller.Ready(ctx, n.Client, net, "True", "VerifiedByBootstrap", "The last Talos verification matches the declared network")
}
