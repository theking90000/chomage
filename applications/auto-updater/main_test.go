package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/auto-updater/policy"
	"github.com/theking90000/chomage/base"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
)

type object = map[string]any

func TestReconciliation(t *testing.T) {
	ctx := t.Context()
	old := "sha256:" + strings.Repeat("a", 64)
	next := "sha256:" + strings.Repeat("b", 64)
	pkg := &u.Unstructured{Object: object{"apiVersion": version, "kind": "Package", "metadata": object{"name": "demo", "uid": "abc", "annotations": object{policy.Annotation: "stable"}}, "spec": object{"digest": old, "repositoryRef": object{"name": "official"}, "chart": "demo"}}}
	repo := &u.Unstructured{Object: object{"apiVersion": version, "kind": "Repository", "metadata": object{"name": "official"}, "spec": object{"url": "oci://example.org/charts/"}}}
	client := fake.NewSimpleDynamicClient(runtime.NewScheme(), pkg, repo)
	rule := policy.Policy{Semver: "^1.0.0", Interval: "1h"}
	a := updater{client: client, name: "auto-updater", namespace: "test", rules: map[string]policy.Policy{"stable": rule}}
	pass := func(want base.State) {
		t.Helper()
		result, err := a.Reconcile(ctx)
		if err != nil || result.State != want {
			t.Fatalf("expected %v: %+v %v", want, result, err)
		}
	}
	pass(base.Pending)
	pass(base.Unknown)
	ready := func(gvr schema.GroupVersionResource, tag string, generation int64) {
		api := client.Resource(gvr).Namespace("test")
		obj, err := api.Get(ctx, "update-abc", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		obj.SetGeneration(2)
		obj.Object["status"] = object{"conditions": []any{object{"type": "Ready", "status": "True", "observedGeneration": generation}}, "latestRef": object{"name": "example.org/charts/demo", "tag": tag, "digest": next}}
		if _, err := api.UpdateStatus(ctx, obj, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	ready(images, "", 2)
	pass(base.Pending)
	ready(policies, "1.1.0", 1)
	pass(base.Unknown)
	ready(policies, "2.0.0", 2)
	pass(base.Unknown)
	ready(policies, "1.1.0", 2)

	git := pkg.DeepCopy()
	gitRule := object{"interval": rule.Interval, "semver": "^2.0.0", "tag": ""}
	requests, publishes := 0, 0
	conflict := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		out := json.NewEncoder(w)
		switch r.URL.Path {
		case "/resources/" + version + "/Package/demo":
			out.Encode(object{"base": "head", "resource": git})
		case "/resources/" + version + "/Repository/official":
			out.Encode(object{"base": "head", "resource": repo})
		case "/resources/" + version + "/Package/auto-updater":
			out.Encode(object{"base": "head", "resource": object{"apiVersion": version, "kind": "Package", "metadata": object{"name": "auto-updater"}, "spec": object{"chart": "auto-updater", "values": object{"policies": object{"stable": gitRule}}}}})
		case "/preview", "/publish":
			var body struct {
				Base, Diff string
				Changes    []struct {
					Operation, Kind, Name string
					Spec                  map[string]string
				}
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Base != "head" || len(body.Changes) != 1 {
				t.Error("bad request")
				return
			}
			c := body.Changes[0]
			if c.Operation != "patch" || c.Kind != "Package" || c.Name != "demo" || len(c.Spec) != 1 || c.Spec["digest"] != next {
				t.Errorf("unexpected patch %+v", c)
			}
			if r.URL.Path == "/preview" {
				out.Encode(object{"url": "repo", "branch": "main", "base": "head", "diff": "review"})
				return
			}
			if body.Diff != "review" {
				t.Error("missing review")
			}
			if conflict {
				w.WriteHeader(409)
				return
			}
			publishes++
			git.Object["spec"].(object)["digest"] = next
			out.Encode(object{"commit": "updated"})
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	a.editor = server.URL
	git.SetAnnotations(nil)
	pass(base.Unknown)
	git.SetAnnotations(pkg.GetAnnotations())
	pass(base.Unknown)              // Git has a different constraint.
	gitRule["semver"] = rule.Semver // An explicit empty tag is equivalent to omission.
	if _, err := a.Reconcile(ctx); err == nil || !strings.Contains(err.Error(), "409") {
		t.Fatal(err)
	}
	conflict = false
	pass(base.Pending)
	pass(base.Unknown) // GitSync hasn't applied the commit yet.
	if publishes != 1 {
		t.Fatal(publishes)
	}
	api := client.Resource(packages)
	if _, err := api.Update(ctx, git, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	client.ClearActions()
	before := requests
	pass(base.Converged)
	if requests != before {
		t.Fatal("called editor at convergence")
	}
	for _, act := range client.Actions() {
		if act.GetVerb() != "list" && act.GetVerb() != "get" {
			t.Fatal(act)
		}
	}
	delete(a.rules, "stable")
	pass(base.Pending)
	pass(base.Blocked)
	for _, gvr := range []schema.GroupVersionResource{policies, images} {
		if _, err := client.Resource(gvr).Namespace(a.namespace).Get(ctx, "update-abc", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
			t.Fatalf("expected %s to be withdrawn, got %v", gvr.Resource, err)
		}
	}
	a.rules["stable"] = rule
	pass(base.Pending)
	ready(images, "", 2)
	pass(base.Pending)
	git.SetAnnotations(nil)
	if _, err := api.Update(ctx, git, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Pending)
	pass(base.Converged)
}

func TestMovingTag(t *testing.T) {
	repo := &u.Unstructured{Object: object{"spec": object{"secretRef": object{"name": "private"}}}}
	p := policy.Policy{Tag: "release.1", Interval: "12h"}
	source, selection := fluxSpecs(repo, "demo", "registry/demo", p)
	if source["secretRef"].(object)["name"] != "private" || selection["filterTags"].(object)["pattern"] != `^release\.1$` || selection["digestReflectionPolicy"] != "Always" || selection["interval"] != "12h" {
		t.Fatal(source, selection)
	}
	for _, bad := range []policy.Policy{{Tag: "main", Semver: "*", Interval: "1h"}, {Tag: "a.*", Interval: "1h"}, {Semver: "?", Interval: "1h"}, {Tag: "main", Interval: "0m"}} {
		if bad.Validate("stable") == nil {
			t.Fatal(bad)
		}
	}
}

func TestExactSignatureTag(t *testing.T) {
	p := policy.Policy{Tag: "release.sig", Interval: "1h"}
	if err := p.Validate("rolling"); err != nil {
		t.Fatal(err)
	}
	source, selection := fluxSpecs(&u.Unstructured{}, "demo", "registry/demo", p)
	exclusions := source["exclusionList"].([]any)
	if len(exclusions) == 0 {
		t.Fatal("Flux defaults an empty exclusion list to exclude .sig")
	}
	for _, pattern := range exclusions {
		if regexp.MustCompile(pattern.(string)).MatchString(p.Tag) {
			t.Fatal("requested tag excluded from scan")
		}
	}
	filter := regexp.MustCompile(selection["filterTags"].(object)["pattern"].(string))
	if !filter.MatchString(p.Tag) || filter.MatchString("other.sig") {
		t.Fatal("expected only the requested tag")
	}
}
