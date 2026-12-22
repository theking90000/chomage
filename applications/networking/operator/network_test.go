package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"filippo.io/age"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

func TestNetworkDependenciesAndRotation(t *testing.T) {
	type fields = map[string]any
	ctx := t.Context()
	doc := func(kind, name string, spec fields) *unstructured.Unstructured {
		obj := controller.Resource(kind)
		obj.SetName(name)
		obj.SetNamespace("apps")
		obj.Object["spec"] = spec
		return obj
	}
	encrypted := func() string {
		id, err := age.GenerateX25519Identity()
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		w, err := age.Encrypt(&buf, id.Recipient())
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write(make([]byte, 32)); err != nil {
			t.Fatal(err)
		}
		if err = w.Close(); err != nil {
			t.Fatal(err)
		}
		return base64.StdEncoding.EncodeToString(buf.Bytes())
	}
	net := doc("Network", "backbone", fields{"subnet": "10.68.0.0/24"})
	machine := doc("Machine", "one", fields{})
	member := doc("NetworkMember", "one-backbone", fields{"machine": "one", "network": "backbone", "address": "10.68.0.1", "endpoint": "192.0.2.1:51820", "key": "wg"})
	key := doc("Key", "wg", fields{"type": "wireguard", "encrypted": encrypted()})
	cluster := doc("Cluster", "workshop", fields{"network": "backbone"})
	assignment := doc("ClusterMember", "node", fields{"machine": "one", "role": "worker"})
	builder := fake.NewClientBuilder().WithStatusSubresource(net).WithObjects(net, machine, member, cluster)
	for _, field := range []string{"network", "key", "machine"} {
		builder.WithIndex(controller.Resource("NetworkMember"), field, func(o client.Object) []string { return []string{controller.SpecString(o, field)} })
	}
	api := builder.Build()
	n := networkController{api}
	name := client.ObjectKeyFromObject(net)
	check := func(want string) {
		t.Helper()
		if result, err := n.Reconcile(ctx, ctrl.Request{NamespacedName: name}); err != nil || !result.IsZero() {
			t.Fatal(err, result)
		}
		if err := n.Get(ctx, name, net); err != nil {
			t.Fatal(err)
		}
		cond, _, _ := unstructured.NestedSlice(net.Object, "status", "conditions")
		if len(cond) == 0 || cond[0].(fields)["reason"] != want || cond[0].(fields)["message"] == "" {
			t.Fatalf("expected %s, got %v", want, cond)
		}
		if want == "BootstrapRequired" && cond[0].(fields)["status"] != "False" {
			t.Fatal("bootstrap must be reported as a blocker")
		}
	}
	if requests := n.referencing("machine")(ctx, machine); len(requests) != 1 || requests[0].NamespacedName != name {
		t.Fatal("machine event lost")
	}
	check("DependencyNotReady")
	if err := n.Create(ctx, key); err != nil {
		t.Fatal(err)
	}
	if requests := n.referencing("key")(ctx, key); len(requests) != 1 || requests[0].NamespacedName != name {
		t.Fatal("key event lost")
	}
	check("NoManagedMembers")
	if err := n.Create(ctx, assignment); err != nil {
		t.Fatal(err)
	}
	if requests := n.referencing("machine")(ctx, assignment); len(requests) != 1 || requests[0].NamespacedName != name {
		t.Fatal("cluster membership event lost")
	}
	check("BootstrapRequired")
	c := instance.Config{Cluster: instance.Cluster{Network: "backbone"}, Networks: map[string]networkingapi.Network{"backbone": {Subnet: "10.68.0.0/24"}}, Machines: map[string]coreapi.Machine{"one": {Role: "worker", Address: "192.0.2.1"}}, NetworkMembers: map[string]networkingapi.NetworkMember{"one-backbone": {Machine: "one", Network: "backbone", Address: "10.68.0.1", Endpoint: "192.0.2.1:51820", Key: "wg"}}}
	plan, err := c.NetworkInputs().Plan("backbone", coreapi.KeySet{"wg": {Type: "wireguard", Encrypted: controller.SpecString(key, "encrypted")}})
	if err != nil {
		t.Fatal(err)
	}
	status := net.Object["status"].(fields)
	status["verifiedPlan"] = plan.Fingerprint
	status["conditions"] = append(status["conditions"].([]any), fields{
		"type": "Other", "status": "True", "reason": "Independent", "message": "",
		"lastTransitionTime": "2025-01-01T00:00:00Z",
	})
	if err := n.Status().Update(ctx, net); err != nil {
		t.Fatal(err)
	}
	check("VerifiedByBootstrap")
	if conditions := net.Object["status"].(fields)["conditions"].([]any); len(conditions) != 2 || conditions[1].(fields)["type"] != "Other" {
		t.Fatal("lost unrelated Network condition")
	}
	version := net.GetResourceVersion()
	if err := n.Get(ctx, client.ObjectKeyFromObject(machine), machine); err != nil {
		t.Fatal(err)
	}
	machine.Object["spec"] = fields{"provisioning": fields{"address": "192.0.2.50"}}
	if err := n.Update(ctx, machine); err != nil {
		t.Fatal(err)
	}
	check("VerifiedByBootstrap")
	if net.GetResourceVersion() != version {
		t.Fatal("unchanged status written")
	}
	// Losing access to the members invalidates readiness, but cannot erase
	// the bootstrap evidence needed when observation recovers.
	broken := networkController{interceptor.NewClient(api, interceptor.Funcs{
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			return context.DeadlineExceeded
		},
	})}
	if _, err := broken.Reconcile(ctx, ctrl.Request{NamespacedName: name}); err == nil {
		t.Fatal("expected a retry for an unavailable member list")
	}
	if err := api.Get(ctx, name, net); err != nil {
		t.Fatal(err)
	}
	cond := net.Object["status"].(fields)["conditions"].([]any)[0].(fields)
	if cond["status"] != "Unknown" || cond["reason"] != "DependencyReadFailed" {
		t.Fatalf("stale network readiness: %v", cond)
	}
	check("VerifiedByBootstrap")
	if err := n.Get(ctx, client.ObjectKeyFromObject(cluster), cluster); err != nil {
		t.Fatal(err)
	}
	delete(cluster.Object["spec"].(fields), "network")
	if err := n.Update(ctx, cluster); err != nil {
		t.Fatal(err)
	}
	check("BootstrapRequired")
	cluster.Object["spec"].(fields)["network"] = "backbone"
	if err := n.Update(ctx, cluster); err != nil {
		t.Fatal(err)
	}
	check("VerifiedByBootstrap")
	duplicate := doc("ClusterMember", "node-copy", fields{"machine": "one", "role": "worker"})
	if err := n.Create(ctx, duplicate); err != nil {
		t.Fatal(err)
	}
	check("InvalidMembership")
	version = net.GetResourceVersion()
	for range 32 {
		check("InvalidMembership")
		if net.GetResourceVersion() != version {
			t.Fatal("rewrote unchanged membership conflict")
		}
	}
	if err := n.Delete(ctx, duplicate); err != nil {
		t.Fatal(err)
	}
	check("VerifiedByBootstrap")
	assignment.Object["spec"].(fields)["role"] = "controlplane"
	if err := n.Update(ctx, assignment); err != nil {
		t.Fatal(err)
	}
	check("BootstrapRequired")
	assignment.Object["spec"].(fields)["role"] = "other"
	if err := n.Update(ctx, assignment); err != nil {
		t.Fatal(err)
	}
	check("InvalidMembership")
	if err := n.Delete(ctx, assignment); err != nil {
		t.Fatal(err)
	}
	check("NoManagedMembers")
	delete(member.Object["spec"].(fields), "machine")
	if err := n.Update(ctx, member); err != nil {
		t.Fatal(err)
	}
	check("NoManagedMembers")
	member.Object["spec"].(fields)["machine"] = "one"
	if err := n.Update(ctx, member); err != nil {
		t.Fatal(err)
	}
	assignment.SetResourceVersion("")
	assignment.Object["spec"] = fields{"machine": "one", "role": "worker"}
	if err := n.Create(ctx, assignment); err != nil {
		t.Fatal(err)
	}
	check("VerifiedByBootstrap")
	key.Object["spec"].(fields)["encrypted"] = encrypted()
	if err := n.Update(ctx, key); err != nil {
		t.Fatal(err)
	}
	check("BootstrapRequired")
}
