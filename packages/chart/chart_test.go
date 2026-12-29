package chart

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"

	"github.com/theking90000/chomage/base"
)

func TestPackageLifecycle(t *testing.T) {
	ctx := t.Context()
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{packages: "PackageList"})
	const name = "chomage-operator"
	create := func(gvr schema.GroupVersionResource, kind string, spec map[string]any) {
		obj := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
		obj.SetGroupVersionKind(group.WithKind(kind))
		obj.SetName(name)
		obj.SetUID("package-uid")
		obj.SetGeneration(1)
		if _, err := client.Resource(gvr).Create(ctx, obj, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	get := func(gvr schema.GroupVersionResource) *unstructured.Unstructured {
		ns := ""
		if gvr == sources || gvr == releases {
			ns = namespace
		}
		obj, err := client.Resource(gvr).Namespace(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return obj
	}
	update := func(gvr schema.GroupVersionResource, obj *unstructured.Unstructured) {
		if _, err := client.Resource(gvr).Namespace(obj.GetNamespace()).Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want base.State) {
		t.Helper()
		for range 10 {
			result, err := reconcile(ctx, client)
			if err != nil {
				t.Fatal(err)
			}
			if result.State == base.Pending {
				continue
			}
			if result.State != want {
				t.Fatalf("got %+v, want %v", result, want)
			}
			return
		}
		t.Fatal("did not settle")
	}
	create(packages, "Package", map[string]any{"repositoryRef": map[string]any{"name": name}, "chart": name, "version": "1.0.0", "values": map[string]any{"identity": map[string]any{"credential": "key"}}})
	check(base.Blocked)
	create(repositories, "Repository", map[string]any{"url": "oci://example.org/charts/"})
	check(base.Waiting)
	ready := func(gvr schema.GroupVersionResource, digest string) {
		obj := get(gvr)
		if !metav1.IsControlledBy(obj, get(packages)) {
			t.Fatal("missing garbage collection owner")
		}
		obj.Object["status"] = map[string]any{"observedGeneration": obj.GetGeneration(), "conditions": []any{map[string]any{"type": "Ready", "status": "True"}}}
		if gvr == sources {
			unstructured.SetNestedField(obj.Object, "1.0.0@"+digest, "status", "artifact", "revision")
		} else {
			unstructured.SetNestedField(obj.Object, digest, "status", "lastAttemptedRevisionDigest")
		}
		update(gvr, obj)
	}
	ready(sources, "sha256:one")
	check(base.Waiting)
	release := get(releases)
	if field(release, "spec", "values", "identity", "credential") != "key" || field(release, "spec", "chartRef", "name") != name {
		t.Fatal(release)
	}
	ready(releases, "sha256:one")
	check(base.Converged)
	client.ClearActions()
	check(base.Converged)
	for _, a := range client.Actions() {
		if a.GetVerb() != "get" && a.GetVerb() != "list" {
			t.Fatal("wrote on converged pass")
		}
	}
	repo := get(repositories)
	unstructured.SetNestedField(repo.Object, "oci://mirror.example.org", "spec", "url")
	update(repositories, repo)
	pkg := get(packages)
	unstructured.SetNestedField(pkg.Object, "2.0.0", "spec", "version")
	unstructured.RemoveNestedField(pkg.Object, "spec", "values")
	update(packages, pkg)
	src := get(sources)
	src.SetGeneration(2)
	update(sources, src)
	check(base.Waiting)
	src = get(sources)
	if field(src, "spec", "url") != "oci://mirror.example.org/"+name || field(src, "spec", "ref", "tag") != "2.0.0" {
		t.Fatal(src)
	}
	ready(sources, "sha256:two")
	check(base.Waiting)
	if field(get(releases), "spec", "values", "identity", "credential") != "" {
		t.Fatal("stale values")
	}
	ready(releases, "sha256:two")
	check(base.Converged)
	release = get(releases)
	release.SetOwnerReferences(nil)
	update(releases, release)
	check(base.Blocked)
}
