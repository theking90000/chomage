package main

import (
	"testing"

	"github.com/theking90000/chomage/base"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic/fake"
	kt "k8s.io/client-go/testing"
)

func TestWatch(t *testing.T) {
	for _, scenario := range []string{
		"programming lost", "custom path", "missing sync", "recreated sync", "terminating sync",
		"missing repository", "unmanaged repository", "terminating repository",
		"shared credential", "transient error", "foreign route",
	} {
		t.Run(scenario, func(t *testing.T) { testWatch(t, scenario) })
	}
}

func testWatch(t *testing.T, scenario string) {
	ctx := t.Context()
	ingress := object{"edge": "internet", "domain": "hooks.example.com"}
	if scenario == "custom path" {
		ingress["path"] = "/prod"
	}
	parent := &u.Unstructured{Object: object{"apiVersion": "git.chomage.dev/v1", "kind": "GitWatch",
		"metadata": object{"name": "prod", "uid": "abc", "resourceVersion": "1", "generation": int64(1)},
		"spec":     object{"provider": "gitlab", "gitSync": "prod", "credentials": "webhook", "ingress": ingress}}}
	sync := &u.Unstructured{Object: object{"apiVersion": "git.chomage.dev/v1", "kind": "GitSync", "metadata": object{"name": "prod", "uid": "original"}}}
	repo := &u.Unstructured{Object: object{"apiVersion": "source.toolkit.fluxcd.io/v1", "kind": "GitRepository", "metadata": object{"name": "prod", "namespace": namespace}}}
	repo.SetOwnerReferences([]meta.OwnerReference{*meta.NewControllerRef(sync, sync.GroupVersionKind())})
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{watches: "GitWatchList"}, sync, repo)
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
		item.SetUID(types.UID(gvr.Resource))
		item.SetResourceVersion("42")
		if _, err := client.Resource(gvr).Namespace(namespace).Update(ctx, item, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	converge := func() {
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
		if scenario != "custom path" {
			rule := route.Object["spec"].(object)["rules"].([]any)[0].(object)
			if _, ok := rule["filters"]; ok || rule["matches"].([]any)[0].(object)["path"].(object)["value"] != "/hook/old" {
				t.Fatal(rule)
			}
		}
		parent := route.Object["spec"].(object)["parentRefs"].([]any)[0].(object)
		if parent["group"] != "edge.chomage.dev" || parent["kind"] != "Edge" || parent["name"] != "internet" || parent["namespace"] != nil {
			t.Fatal(parent)
		}
		route.SetGeneration(1)
		route.Object["status"] = object{"parents": []any{object{
			"controllerName": "ingress.chomage.dev/controller", "parentRef": parent,
			"conditions": conditions("Accepted", "ResolvedRefs", "DNSReady", "TLSReady", "Programmed")}}}
		save(routes, route)
		pass(base.Pending)
		pass(base.Converged)
		live, err := client.Resource(watches).Get(ctx, "prod", meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		path := "/hook/old"
		if scenario == "custom path" {
			path = "/prod"
		}
		if field(live, "status", "url") != "https://hooks.example.com"+path {
			t.Fatal(live)
		}
	}
	converge()
	receiver, route := child(receivers), child(routes)
	if scenario == "programming lost" {
		parent := route.Object["status"].(object)["parents"].([]any)[0].(object)
		conditions := parent["conditions"].([]any)
		parent["conditions"] = conditions[:len(conditions)-1]
		save(routes, route)
		pass(base.Pending)
		pass(base.Blocked)
		programmed := conditions[len(conditions)-1].(object)
		programmed["status"] = "False"
		parent["conditions"] = conditions
		save(routes, route)
		pass(base.Blocked)
		live, err := client.Resource(watches).Get(ctx, "prod", meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if live.Object["status"].(object)["ready"] != false || field(live, "status", "reason") != "IngressPending" {
			t.Fatal(live.Object["status"])
		}
		programmed["status"] = "True"
		programmed["observedGeneration"] = int64(0)
		save(routes, route)
		pass(base.Blocked)
		programmed["observedGeneration"] = route.GetGeneration()
		save(routes, route)
		pass(base.Pending)
		pass(base.Converged)
		return
	}
	if scenario == "custom path" {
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
		return
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	syncAPI := client.Resource(syncs)
	repoAPI := client.Resource(repositories).Namespace(namespace)
	switch scenario {
	case "transient error":
		unavailable := true
		client.PrependReactor("get", "gitrepositories", func(kt.Action) (bool, runtime.Object, error) {
			if unavailable {
				return true, nil, apierrors.NewServiceUnavailable("retry")
			}
			return false, nil, nil
		})
		pass(base.Pending)
		pass(base.Blocked)
		for _, gvr := range []schema.GroupVersionResource{routes, receivers, secrets} {
			child(gvr)
		}
		unavailable = false
		pass(base.Pending)
		pass(base.Converged)
		return
	case "missing sync", "recreated sync":
		check(syncAPI.Delete(ctx, "prod", meta.DeleteOptions{}))
		if scenario == "recreated sync" {
			sync.SetUID("replacement")
			_, err := syncAPI.Create(ctx, sync, meta.CreateOptions{})
			check(err)
		}
	case "terminating sync":
		now := meta.Now()
		sync.SetDeletionTimestamp(&now)
		_, err := syncAPI.Update(ctx, sync, meta.UpdateOptions{})
		check(err)
	case "terminating repository":
		now := meta.Now()
		repo.SetDeletionTimestamp(&now)
		save(repositories, repo)
	case "unmanaged repository":
		repo.SetOwnerReferences(nil)
		save(repositories, repo)
	case "shared credential":
		sync.Object["spec"] = object{"credentials": "webhook"}
		_, err := syncAPI.Update(ctx, sync, meta.UpdateOptions{})
		check(err)
	case "foreign route":
		route.SetOwnerReferences(nil)
		save(routes, route)
		fallthrough
	case "missing repository":
		check(repoAPI.Delete(ctx, "prod", meta.DeleteOptions{}))
	}
	for _, gvr := range []schema.GroupVersionResource{routes, receivers, secrets} {
		if scenario == "foreign route" && gvr == routes {
			continue
		}
		pass(base.Pending)
		deletes := 0
		for _, action := range client.Actions() {
			if d, ok := action.(kt.DeleteAction); ok && action.GetVerb() == "delete" {
				deletes++
				pre := d.GetDeleteOptions().Preconditions
				if d.GetResource() != gvr || pre == nil || pre.UID == nil || string(*pre.UID) != gvr.Resource || pre.ResourceVersion == nil || *pre.ResourceVersion != "42" {
					t.Fatal(d)
				}
			}
		}
		if deletes != 1 {
			t.Fatal(client.Actions())
		}
	}
	pass(base.Blocked)
	live, err := client.Resource(watches).Get(ctx, "prod", meta.GetOptions{})
	check(err)
	if live.Object["status"].(object)["ready"] != false || field(live, "status", "url") != "" {
		t.Fatal(live)
	}
	if scenario == "foreign route" {
		_, err := client.Resource(routes).Namespace(namespace).Get(ctx, route.GetName(), meta.GetOptions{})
		check(err)
	}
	if scenario == "recreated sync" {
		repo.SetOwnerReferences([]meta.OwnerReference{*meta.NewControllerRef(sync, sync.GroupVersionKind())})
		save(repositories, repo)
		converge()
	}
}
