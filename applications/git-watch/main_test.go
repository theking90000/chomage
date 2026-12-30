package main

import (
	"testing"

	"github.com/theking90000/chomage/base"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
)

func TestWatch(t *testing.T) {
	ctx := t.Context()
	ingress := object{"edge": "internet", "domain": "hooks.example.com", "path": "/prod"}
	parent := &u.Unstructured{Object: object{"apiVersion": "git.chomage.dev/v1", "kind": "GitWatch",
		"metadata": object{"name": "prod", "uid": "abc", "resourceVersion": "1", "generation": int64(1)},
		"spec":     object{"provider": "gitlab", "gitSync": "prod", "credentials": "webhook", "ingress": ingress}}}
	sync := &u.Unstructured{Object: object{"apiVersion": "git.chomage.dev/v1", "kind": "GitSync", "metadata": object{"name": "prod"}}}
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{watches: "GitWatchList"}, sync)
	if _, err := client.Resource(watches).Create(ctx, parent, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass := func(want base.State) {
		t.Helper()
		client.ClearActions()
		result, err := (agent{client}).Reconcile(ctx)
		if err != nil || result.State != want {
			t.Fatalf("want %v, got %+v %v", want, result, err)
		}
		if want != base.Pending {
			for _, a := range client.Actions() {
				if a.GetVerb() != "list" && a.GetVerb() != "get" {
					t.Fatal("unexpected write", a.GetVerb())
				}
			}
		}
	}
	child := func(gvr schema.GroupVersionResource) *u.Unstructured {
		t.Helper()
		obj, err := client.Resource(gvr).Namespace(namespace).Get(ctx, "git-watch-abc", meta.GetOptions{})
		if err != nil || !meta.IsControlledBy(obj, parent) {
			t.Fatal(gvr, err)
		}
		return obj
	}
	save := func(gvr schema.GroupVersionResource, item *u.Unstructured) {
		t.Helper()
		if _, err := client.Resource(gvr).Namespace(namespace).Update(ctx, item, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	pass(base.Pending)
	secret := child(secrets)
	if secret.GetAnnotations()[token] != "webhook" || secret.Object["data"] != nil {
		t.Fatal("wrong token request")
	}
	pass(base.Pending)
	pass(base.Blocked)
	secret.Object["data"] = object{"token": "dGVzdA=="}
	save(secrets, secret)
	pass(base.Pending)
	receiver := child(receivers)
	events, _, _ := u.NestedStringSlice(receiver.Object, "spec", "events")
	if len(events) != 1 || events[0] != "Push Hook" {
		t.Fatal(events)
	}
	pass(base.Pending)
	pass(base.Blocked)
	conditions := func(names ...string) []any {
		var result []any
		for _, n := range names {
			result = append(result, object{"type": n, "status": "True", "observedGeneration": int64(1)})
		}
		return result
	}
	receiver.SetGeneration(1)
	receiver.Object["status"] = object{"conditions": conditions("Ready"), "webhookPath": "/hook/old"}
	save(receivers, receiver)
	pass(base.Pending)
	route := child(routes)
	route.SetGeneration(1)
	route.Object["status"] = object{"parents": []any{object{
		"controllerName": "ingress.chomage.dev/controller", "parentRef": object{"name": "internet", "namespace": "chomage-ingress"},
		"conditions": conditions("Accepted", "ResolvedRefs", "DNSReady", "TLSReady")}}}
	save(routes, route)
	pass(base.Pending)
	pass(base.Converged)
	receiver.Object["status"].(object)["webhookPath"] = "/hook/new"
	save(receivers, receiver)
	pass(base.Pending)
	route = child(routes)
	rule := route.Object["spec"].(object)["rules"].([]any)[0].(object)
	filter := rule["filters"].([]any)[0].(object)
	if filter["urlRewrite"].(object)["path"].(object)["replaceFullPath"] != "/hook/new" || rule["matches"].([]any)[0].(object)["path"].(object)["value"] != "/prod" {
		t.Fatal(rule)
	}
	route.SetOwnerReferences(nil)
	save(routes, route)
	pass(base.Pending)
	pass(base.Blocked)
}
