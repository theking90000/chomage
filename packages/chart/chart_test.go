package chart

import (
	"strings"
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
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{packages: "PackageList", repositories: "RepositoryList"})
	const name = "chomage-operator"
	one := "sha256:" + strings.Repeat("1", 64)
	two := "sha256:" + strings.Repeat("2", 64)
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
	create(packages, "Package", map[string]any{"repositoryRef": map[string]any{"name": name}, "chart": name, "digest": one, "values": map[string]any{"identity": map[string]any{"credential": "key"}}})
	check(base.Blocked)
	create(repositories, "Repository", map[string]any{"url": "oci://example.org/charts/", "secretRef": map[string]any{"name": "existing"}})
	check(base.Unknown)
	ready := func(gvr schema.GroupVersionResource, digest string) {
		obj := get(gvr)
		if !metav1.IsControlledBy(obj, get(packages)) {
			t.Fatal("missing garbage collection owner")
		}
		obj.Object["status"] = map[string]any{"observedGeneration": obj.GetGeneration(), "conditions": []any{map[string]any{"type": "Ready", "status": "True"}}}
		if gvr == sources {
			unstructured.SetNestedField(obj.Object, digest, "status", "artifact", "revision")
		} else {
			unstructured.SetNestedField(obj.Object, digest, "status", "lastAttemptedRevisionDigest")
		}
		update(gvr, obj)
	}
	if field(get(sources), "spec", "secretRef", "name") != "existing" {
		t.Fatal("missing external registry reference")
	}
	ready(sources, one)
	check(base.Unknown)
	release := get(releases)
	if field(release, "spec", "values", "identity", "credential") != "key" || field(release, "spec", "chartRef", "name") != name {
		t.Fatal(release)
	}
	ready(releases, one)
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
	unstructured.RemoveNestedField(repo.Object, "spec", "secretRef")
	unstructured.SetNestedField(repo.Object, "encrypted", "spec", "credentialRef", "name")
	update(repositories, repo)
	pkg := get(packages)
	unstructured.SetNestedField(pkg.Object, two, "spec", "digest")
	unstructured.RemoveNestedField(pkg.Object, "spec", "values")
	update(packages, pkg)
	src := get(sources)
	src.SetGeneration(2)
	update(sources, src)
	check(base.Unknown)
	src = get(sources)
	if field(src, "spec", "url") != "oci://mirror.example.org/"+name || field(src, "spec", "ref", "digest") != two || field(src, "spec", "ref", "tag") != "" {
		t.Fatal(src)
	}
	auth := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "secrets"}).Namespace(namespace)
	secret, err := auth.Get(ctx, field(src, "spec", "secretRef", "name"), metav1.GetOptions{})
	if err != nil || secret.GetAnnotations()[registryAnnotation] != "encrypted" || !metav1.IsControlledBy(secret, repo) {
		t.Fatal("missing registry credential request", err)
	}
	ready(sources, one)
	check(base.Unknown)
	ready(sources, two)
	check(base.Unknown)
	if field(get(releases), "spec", "values", "identity", "credential") != "" {
		t.Fatal("stale values")
	}
	ready(releases, two)
	check(base.Converged)
	unstructured.RemoveNestedField(repo.Object, "spec", "credentialRef")
	update(repositories, repo)
	check(base.Converged)
	if field(get(sources), "spec", "secretRef", "name") != "" {
		t.Fatal("stale registry reference")
	}
	if _, err := auth.Get(ctx, secret.GetName(), metav1.GetOptions{}); err == nil {
		t.Fatal("stale registry Secret")
	}
	release = get(releases)
	release.SetOwnerReferences(nil)
	update(releases, release)
	check(base.Blocked)
}
