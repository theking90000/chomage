package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
)

func clone(o object) object {
	raw, _ := json.Marshal(o)
	var out object
	if err := json.Unmarshal(raw, &out); err != nil {
		panic(err)
	}
	return out
}

// Independently enforce the exact wire preconditions and the only two
// replacements. A stale patch never updates the simulated binding.
func (k *fake) grant(_ context.Context, key string, patch []object, dry bool) (object, error) {
	live := k.live[key]
	if key != helmCRB && key != adminCRB || len(patch) != 7 || live == nil {
		return nil, errAPI
	}
	m := child(live, "metadata")
	const annotation = "/metadata/annotations/chomage.dev~1flux-export"
	tests := []object{
		{"op": "test", "path": "/metadata/uid", "value": m["uid"]},
		{"op": "test", "path": "/metadata/resourceVersion", "value": m["resourceVersion"]},
		{"op": "test", "path": annotation, "value": child(m, "annotations")[exportAnnotation]},
		{"op": "test", "path": "/roleRef", "value": live["roleRef"]},
		{"op": "test", "path": "/subjects", "value": live["subjects"]},
	}
	if !reflect.DeepEqual(tests, patch[:5]) || patch[5]["op"] != "replace" || patch[5]["path"] != "/subjects" ||
		!reflect.DeepEqual(patch[6], object{"op": "replace", "path": annotation, "value": "sha256:" + helmHash}) {
		return nil, errChanged
	}
	got := clone(live)
	got["subjects"] = patch[5]["value"]
	child(got, "metadata", "annotations")[exportAnnotation] = patch[6]["value"]
	if !dry {
		child(got, "metadata")["resourceVersion"] = "2"
	}
	if k.intercept != nil {
		if err := k.intercept(got, dry); err != nil {
			return nil, err
		}
	}
	if dry {
		k.preview = append(k.preview, key)
	} else {
		k.created = append(k.created, key)
		k.live[key] = got
	}
	return got, nil
}

func ownedBase(t *testing.T, c instance.Config, base []object, bound bool) *fake {
	t.Helper()
	k := fresh()
	var uid string
	for _, doc := range base {
		o, err := k.create(t.Context(), bind(doc, uid), false)
		if err != nil {
			t.Fatal(err)
		}
		if uid == "" {
			uid = field(child(o, "metadata"), "uid")
		}
	}
	k.created = nil
	k.evidence.Flux = reconcile.Flux{Observed: true, SourceReady: true, KustomizeReady: true, Version: Version}
	if !bound {
		return k
	}
	git, err := expectedGit(c)
	if err != nil {
		t.Fatal(err)
	}
	for kind, doc := range git {
		m := child(doc, "metadata")
		m["uid"], m["resourceVersion"] = "10000000-1111-4222-8333-000000000022", "123"
		m["finalizers"] = []any{"finalizers.fluxcd.io"}
		fields := object{}
		for key := range child(doc, "spec") {
			fields["f:"+key] = object{}
		}
		m["managedFields"] = []any{object{
			"manager": "chomage-bootstrap", "operation": "Update", "apiVersion": doc["apiVersion"], "fieldsType": "FieldsV1",
			"fieldsV1": object{"f:spec": fields, "f:metadata": object{"f:labels": object{"f:chomage.dev/owner": object{}, "f:chomage.dev/instance": object{}}}},
		}}
		if kind == "GitRepository" {
			child(doc, "spec")["timeout"] = "60s"
		} else {
			m["uid"] = "10000000-1111-4222-8333-000000000023"
			child(doc, "spec")["force"] = false
		}
		k.live[id(doc)] = doc
	}
	k.evidence.Flux.Sources, k.evidence.Flux.Reconcilers = 1, 1
	return k
}

func TestEnrollHelm(t *testing.T) {
	c := withApplication(t, synthetic())
	base, target := resources(t, false), resources(t, true)
	for _, bound := range []bool{false, true} {
		k := ownedBase(t, c, base, bound)
		called := 0
		confirm := func(_ instance.Config, ops []string) bool {
			called++
			if len(ops) != 5 || !strings.Contains(ops[2], "granting crd-controller-flux-system") ||
				!strings.Contains(ops[3], "granting cluster-admin") || !strings.Contains(ops[4], "with cluster-admin") {
				t.Fatal("incomplete privileges", ops)
			}
			return true
		}
		plan, err := install(t.Context(), k, c, Options{Helm: true, PlanOnly: true, Authorize: confirm}, target)
		if err != nil || plan.Verified || len(plan.Proposed) != 5 || called != 0 || len(k.created)+len(k.preview) != 0 {
			t.Fatal("expected read-only plan", err, plan)
		}
		for _, opts := range []Options{{Helm: true}, {Helm: true, Authorize: func(instance.Config, []string) bool { return false }}} {
			if _, err := enroll(t.Context(), k, c, opts, base, target, k.controllers()); err == nil || len(k.created)+len(k.preview) != 0 {
				t.Fatal("missing approval")
			}
		}
		r, err := install(t.Context(), k, c, Options{Helm: true, Authorize: confirm}, target)
		want := []string{helmCRD, helmSA, helmCRB, adminCRB, helmDeployment}
		if err != nil || !r.Verified || !slices.Equal(r.Applied, plan.Proposed) || called != 1 ||
			!slices.Equal(k.created, want) || !slices.Equal(k.preview, want) {
			t.Fatal("enrollment failed", err, r, k.created)
		}
		for key, o := range k.controllers() {
			wantHash := baseHash
			if slices.Contains(want, key) {
				wantHash = helmHash
			}
			if child(o, "metadata", "annotations")[exportAnnotation] != "sha256:"+wantHash {
				t.Fatal("unexpected retag", key)
			}
		}
		k.foreign = "HelmRelease"
		r, err = install(t.Context(), k, c, Options{Helm: true, Authorize: confirm}, target)
		if err != nil || !r.Verified || len(r.Proposed)+len(r.Applied) != 0 || called != 1 || !slices.Equal(k.created, want) {
			t.Fatal("enrollment was not idempotent", err)
		}
	}
}

func (k *fake) controllers() map[string]object {
	out := map[string]object{}
	for key, o := range k.live {
		if collections[field(o, "kind")] != "" {
			out[key] = o
		}
	}
	return out
}

func TestResumeOnlyVerifiedEnrollmentPrefix(t *testing.T) {
	c := withApplication(t, synthetic())
	base, target := resources(t, false), resources(t, true)
	want := []string{helmCRD, helmSA, helmCRB, adminCRB, helmDeployment}
	for i, at := range want {
		t.Run(at, func(t *testing.T) {
			k := ownedBase(t, c, base, true)
			k.intercept = func(o object, dry bool) error {
				if !dry && id(o) == at {
					return errAPI
				}
				return nil
			}
			opts := Options{Helm: true, Authorize: approve}
			r, err := enroll(t.Context(), k, c, opts, base, target, k.controllers())
			if !errors.Is(err, errAPI) || r.Verified || len(r.Applied) != i || !slices.Equal(k.created, want[:i]) {
				t.Fatal("unsafe interruption", err, r)
			}
			k.intercept = nil
			before := len(k.preview)
			if _, err = enroll(t.Context(), k, c, Options{Helm: true}, base, target, k.controllers()); err == nil || len(k.preview) != before {
				t.Fatal("resume without fresh approval")
			}
			r, err = enroll(t.Context(), k, c, opts, base, target, k.controllers())
			if err != nil || !r.Verified || len(r.Applied) != len(want)-i || !slices.Equal(k.created, want) {
				t.Fatal("failed to resume", err, r)
			}
		})
	}
}

func TestPlatformAndInstanceBindings(t *testing.T) {
	c := withApplication(t, synthetic())
	c.Registries = map[string]coreapi.Registry{"packages": {Repository: "registry.example.org/product"}}
	c.Applications = map[string]coreapi.Application{coreapi.PlatformName: {Package: coreapi.Package{Registry: "packages", Name: "releases/chomage"}, Version: "1.0.0", Digest: "sha256:" + strings.Repeat("d", 64)}}
	all, err := expectedBindings(c)
	if err != nil || all["Kustomization/chomage-sync/chomage-platform"] == nil || all["Kustomization/chomage-sync/chomage-crds"] == nil {
		t.Fatal("missing platform reconciliation", err)
	}
	git, err := expectedGit(c)
	if err != nil || field(child(git["Kustomization"], "spec", "sourceRef"), "kind") != "GitRepository" {
		t.Fatal("instance sync confused with platform sync", err)
	}
}
