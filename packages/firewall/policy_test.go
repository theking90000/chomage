package firewall

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"

	"github.com/theking90000/chomage/base"
)

func examplePolicy() *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: object{
		"apiVersion": policies.GroupVersion().String(), "kind": "FirewallPolicy", "metadata": object{"name": "scrape"},
		"spec": object{"protocol": "tcp", "ports": []any{int64(10250)}, "nodeSelector": object{},
			"sources": []any{object{"namespace": "system", "podSelector": object{"matchLabels": object{"app": "scraper"}}}}},
	}}
}

func TestPolicyMembership(t *testing.T) {
	ctx := t.Context()
	p := examplePolicy()
	p.SetUID("policy")
	p.Object["spec"].(object)["nodeSelector"] = object{"matchLabels": object{"pool": "a"}}
	node := func(name, pool string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: object{"apiVersion": "v1", "kind": "Node", "metadata": object{"name": name, "uid": "uid-" + name, "labels": object{"pool": pool}}}}
	}
	pod := func(ns, name, ip string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: object{"apiVersion": "v1", "kind": "Pod", "metadata": object{"namespace": ns, "name": name, "labels": object{"app": "scraper"}}, "status": object{"podIPs": []any{object{"ip": ip}}}}}
	}
	host := pod("system", "host", "10.0.0.2")
	host.Object["spec"] = object{"hostNetwork": true}
	done := pod("system", "done", "10.0.0.3")
	done.Object["status"].(object)["phase"] = "Succeeded"
	other := pod("system", "other", "10.0.0.4")
	other.SetLabels(nil)
	k := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		policies: "FirewallPolicyList", rules: "FirewallRuleList", nodeResource: "NodeList", pods: "PodList",
	}, example(), node("one", "a"), node("two", "b"), host, done, other, pod("elsewhere", "scraper", "10.0.0.5"), pod("system", "scraper", "10.0.0.1"))
	if _, err := k.Resource(policies).Create(ctx, p, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	api := k.Resource(rules)
	check := func(state base.State, expected map[string][]string) {
		t.Helper()
		k.ClearActions()
		result, err := reconcilePolicies(ctx, k)
		if err != nil || result.State != state {
			t.Fatalf("%+v %v", result, err)
		}
		if state == base.Converged {
			for _, a := range k.Actions() {
				if a.GetVerb() != "list" {
					t.Fatalf("unexpected action %v", a)
				}
			}
		}
		list, err := api.List(ctx, metav1.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		got := map[string][]string{}
		for i := range list.Items {
			obj := &list.Items[i]
			if obj.GetName() == example().GetName() {
				continue
			}
			if !metav1.IsControlledBy(obj, p) {
				t.Fatal("missing policy owner")
			}
			machine, _, _ := unstructured.NestedString(obj.Object, "spec", "machine")
			got[machine], _, _ = unstructured.NestedStringSlice(obj.Object, "spec", "sources")
		}
		if len(list.Items) != len(expected)+1 || !reflect.DeepEqual(got, expected) {
			t.Fatalf("rules %v, want %v and manual rule", got, expected)
		}
	}
	initial := map[string][]string{"one": {"10.0.0.1/32"}}
	check(base.Pending, initial)
	check(base.Converged, initial)
	if _, err := k.Resource(nodeResource).Update(ctx, node("two", "a"), metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	scraper := pod("system", "scraper", "fd00::1")
	scraper.Object["status"].(object)["podIPs"] = []any{object{"ip": "fd00::1"}, object{"ip": "10.0.0.9"}}
	if _, err := k.Resource(pods).Namespace("system").Update(ctx, scraper, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	ips := []string{"10.0.0.9/32", "fd00::1/128"}
	check(base.Pending, map[string][]string{"one": ips, "two": ips})
	if _, err := k.Resource(nodeResource).Update(ctx, node("one", "b"), metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	check(base.Pending, map[string][]string{"two": ips})
	fail := true
	k.PrependReactor("list", "pods", func(ktesting.Action) (bool, runtime.Object, error) {
		if fail {
			return true, nil, errors.New("unavailable")
		}
		return false, nil, nil
	})
	if _, err := reconcilePolicies(ctx, k); err == nil {
		t.Fatal("ignored missing pod inventory")
	}
	fail = false
	check(base.Converged, map[string][]string{"two": ips})
	now := metav1.Now()
	scraper.SetDeletionTimestamp(&now)
	if _, err := k.Resource(pods).Namespace("system").Update(ctx, scraper, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	check(base.Pending, map[string][]string{})
	check(base.Converged, map[string][]string{})

	// Node grants are explicit. Never infer a host grant from a selected pod.
	src := node("one", "b")
	src.Object["status"] = object{"addresses": []any{
		object{"type": "ExternalIP", "address": "192.0.2.1"},
		object{"type": "InternalIP", "address": "10.1.1.1"},
	}}
	if _, err := k.Resource(nodeResource).Update(ctx, src, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	p.Object["spec"].(object)["sources"] = []any{object{"nodeSelector": object{"matchLabels": object{"pool": "b"}}}}
	if _, err := k.Resource(policies).Update(ctx, p, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	check(base.Pending, map[string][]string{"two": {"10.1.1.1/32"}})
	check(base.Converged, map[string][]string{"two": {"10.1.1.1/32"}})

	// Exceeding the rule limit must withdraw stale access.
	var addresses []any
	for i := 1; i <= 257; i++ {
		addresses = append(addresses, object{"type": "InternalIP", "address": fmt.Sprintf("fd00::%x", i)})
	}
	src.Object["status"] = object{"addresses": addresses}
	if _, err := k.Resource(nodeResource).Update(ctx, src, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	check(base.Pending, map[string][]string{})
	check(base.Blocked, map[string][]string{})
}

// A finalizer waiting for the old machine must not prevent a new Node with
// the same name from receiving a separately bound rule.
func TestPolicyNodeReplacement(t *testing.T) {
	ctx := t.Context()
	p := examplePolicy()
	p.SetUID("policy")
	p.Object["spec"].(object)["sources"] = []any{object{"nodeSelector": object{"matchLabels": object{"role": "source"}}}}
	node := &unstructured.Unstructured{Object: object{
		"apiVersion": "v1", "kind": "Node",
		"metadata": object{"name": "one", "uid": "old", "labels": object{"role": "source"}},
		"status":   object{"addresses": []any{object{"type": "InternalIP", "address": "10.0.0.1"}}},
	}}
	k := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		nodeResource: "NodeList", rules: "FirewallRuleList",
	}, node)
	api := k.Resource(rules)
	list := func() []unstructured.Unstructured {
		t.Helper()
		l, err := api.List(ctx, metav1.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return l.Items
	}
	step := func(want base.State) {
		t.Helper()
		if result, err := syncPolicy(ctx, k, p, list()); err != nil || result.State != want {
			t.Fatalf("%+v %v", result, err)
		}
	}
	step(base.Pending)
	old := list()[0]
	old.SetUID("old-rule")
	old.SetFinalizers([]string{finalizer})
	old.Object["status"] = object{"hardwareUUID": originalID}
	if _, err := api.Update(ctx, &old, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	// Model Kubernetes retaining a terminating child while cleanup is blocked.
	k.PrependReactor("delete", "firewallrules", func(a ktesting.Action) (bool, runtime.Object, error) {
		if a.(ktesting.DeleteAction).GetName() != old.GetName() {
			t.Fatal("unexpected deletion")
		}
		now := metav1.Now()
		old.SetDeletionTimestamp(&now)
		return true, nil, nil
	})
	node.SetUID("new")
	if _, err := k.Resource(nodeResource).Update(ctx, node, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	step(base.Pending)
	if old.GetDeletionTimestamp() == nil {
		t.Fatal("original rule was not withdrawn")
	}
	if _, err := api.Update(ctx, &old, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	step(base.Converged)
	children := list()
	if len(children) != 2 {
		t.Fatalf("expected separate rules, got %d", len(children))
	}
	for i := range children {
		child := &children[i]
		if child.GetName() == old.GetName() {
			if !reflect.DeepEqual(child.Object, old.Object) {
				t.Fatal("changed the original hardware binding")
			}
		} else if child.Object["status"] != nil || len(child.GetFinalizers()) > 0 || !metav1.IsControlledBy(child, p) {
			t.Fatal("replacement must start unbound")
		}
	}
}
