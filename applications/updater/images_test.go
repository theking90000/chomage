package main

import (
	"context"
	"strings"
	"testing"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/integrations/flux/source"
)

func imageFor(t *testing.T, k client.Client, kind, app string) *object {
	t.Helper()
	o := imageResource(kind)
	if err := k.Get(t.Context(), client.ObjectKey{Namespace: coreapi.DefaultWorkloads, Name: imagePrefix + app}, o); err != nil {
		t.Fatal(err)
	}
	return o
}

func reconcileTestPolicy(t *testing.T, c controller, policy *object) {
	t.Helper()
	key := client.ObjectKeyFromObject(policy)
	if _, err := c.Reconcile(t.Context(), ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(t.Context(), key, policy); err != nil {
		t.Fatal(err)
	}
}

func reflecting(t *testing.T, k client.Client, policy, app *object) controller {
	t.Helper()
	digest := "sha256:" + strings.Repeat("b", 64)
	c := controller{Client: k, live: k, metadata: func(_ context.Context, _ coreapi.Registry, pin coreapi.Application, platform bool, _ string, _ []byte) (string, error) {
		if pin.Digest != digest || platform != (app.GetName() == coreapi.PlatformName) {
			t.Errorf("unexpected metadata input %+v", pin)
		}
		return "1.1.0", nil
	}, verifyPlatform: func(_ context.Context, _ coreapi.Registry, pin coreapi.Application, _ string, _ []byte) error {
		if pin.Digest != digest || pin.Version != "1.1.0" {
			t.Errorf("wrong platform verification %+v", pin)
		}
		return nil
	}}
	reconcileTestPolicy(t, c, policy)
	for _, kind := range []string{"ImageRepository", "ImagePolicy"} {
		o := imageFor(t, k, kind, app.GetName())
		if !owned(policy, o) || o.GetLabels()[managedLabel] != "true" {
			t.Fatal("missing policy ownership")
		}
		o.SetUID(types.UID(kind))
		o.SetGeneration(1)
		if _, err := source.SetReady(o, "True", "Succeeded", ""); err != nil {
			t.Fatal(err)
		}
		if kind == "ImagePolicy" {
			path := "example.org/team/" + source.Application(app.Object).Package.Name
			o.Object["status"].(fields)["latestRef"] = fields{"name": path, "tag": "main", "digest": digest}
		}
		if err := k.Update(t.Context(), o); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func TestFluxSelection(t *testing.T) {
	policy, registry, app := declarations()
	policy.Object["spec"].(fields)["mode"] = "Notify"
	approval := &core.ConfigMap{Data: map[string]string{"community": "example.org/team", "community.credential": ""}}
	approval.Name, approval.Namespace = coreapi.RegistryApprovals, coreapi.DefaultWorkloads
	approval.Labels = map[string]string{"chomage.dev/owner": "bootstrap", "chomage.dev/instance": "11223344-5566-7788-9900-aabbccddeeff"}
	k := fake.NewClientBuilder().WithStatusSubresource(policy).WithObjects(policy, registry, app, approval).Build()
	c := reflecting(t, k, policy, app)
	check := func(reason string) fields {
		t.Helper()
		reconcileTestPolicy(t, c, policy)
		results, _, _ := unstructured.NestedSlice(policy.Object, "status", "applications")
		if len(results) != 1 || results[0].(fields)["reason"] != reason {
			t.Fatalf("expected %s, got %+v", reason, results)
		}
		return results[0].(fields)
	}
	update := func(o *object) {
		t.Helper()
		if err := k.Update(t.Context(), o); err != nil {
			t.Fatal(err)
		}
	}
	repo := imageFor(t, k, "ImageRepository", "welcome")
	sel := imageFor(t, k, "ImagePolicy", "welcome")
	spec := sel.Object["spec"].(fields)
	if spec["digestReflectionPolicy"] != "Always" || spec["interval"] != "12h" || spec["filterTags"].(fields)["pattern"] != "^main$" ||
		repo.Object["spec"].(fields)["secretRef"] != nil {
		t.Fatal("incorrect mutable track", spec)
	}
	result := check("UpdateAvailable")
	if result["availableVersion"] != "1.1.0" || result["availableDigest"] != "sha256:"+strings.Repeat("b", 64) {
		t.Fatal(result)
	}
	check("UpdateAvailable")
	if !c.unchanged(t.Context(), repo) || !c.unchanged(t.Context(), sel) {
		t.Fatal("converged children rewritten")
	}
	sel.SetGeneration(2)
	update(sel)
	check("WaitingForFlux")
	source.SetReady(sel, "True", "Succeeded", "")
	sel.Object["status"].(fields)["latestRef"].(fields)["name"] = "foreign.org/path"
	update(sel)
	check("SelectionPending")
	sel.Object["status"].(fields)["latestRef"].(fields)["name"] = "example.org/team/charts/http"
	update(sel)
	app.Object["spec"].(fields)["version"] = "1.2.0"
	update(app)
	check("Downgrade")
	app.Object["spec"].(fields)["version"] = "1.1.0"
	app.Object["spec"].(fields)["digest"] = "sha256:" + strings.Repeat("c", 64)
	update(app)
	check("UpdateAvailable")

	policy.Object["spec"].(fields)["track"] = fields{"semver": "patch"}
	update(policy)
	check("WaitingForFlux")
	sel = imageFor(t, k, "ImagePolicy", "welcome")
	expr, _, _ := unstructured.NestedString(sel.Object, "spec", "policy", "semver", "range")
	if expr != ">=1.1.0 1.1.x" {
		t.Fatal(expr)
	}
	sel.SetGeneration(3)
	source.SetReady(sel, "True", "Succeeded", "")
	sel.Object["status"].(fields)["latestRef"].(fields)["tag"] = "1.1.1"
	update(sel)
	check("InvalidArtifact")
	sel.Object["status"].(fields)["latestRef"].(fields)["tag"] = "1.1.0"
	update(sel)
	check("DigestChanged")
	owners := sel.GetOwnerReferences()
	owners[0].UID = "other-owner"
	sel.SetOwnerReferences(owners)
	update(sel)
	check("DiscoveryConflict")
	policy.Object["spec"].(fields)["applications"] = []any{"another"}
	update(policy)
	check("ApplicationMissing")
	if !c.unchanged(t.Context(), sel) {
		t.Fatal("modified foreign selection")
	}
	if err := k.Get(t.Context(), client.ObjectKeyFromObject(sel), imageResource("ImageRepository")); !apierrors.IsNotFound(err) {
		t.Fatal("withdrawn target still scanned", err)
	}
}
