package main

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/distribution"
)

func declaration(kind, name string, spec fields) *object {
	o := resource(kind)
	o.SetNamespace(coreapi.DefaultWorkloads)
	o.SetName(name)
	o.SetUID("test-owner")
	o.SetGeneration(2)
	o.SetLabels(map[string]string{"kustomize.toolkit.fluxcd.io/name": coreapi.PlatformName, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultSync})
	o.Object["spec"] = spec
	return o
}

func declarations() (*object, *object, *object) {
	policy := declaration("UpdatePolicy", "weekly", fields{"applications": []any{"welcome"}, "mode": "Automatic", "interval": "12h", "track": fields{"tag": "main"}})
	registry := declaration("Registry", "community", fields{"repository": "example.org/team"})
	app := declaration("Application", "welcome", fields{"version": "1.0.0", "package": fields{"registry": "community", "name": "charts/http"}, "values": fields{"replicas": int64(2)}})
	return policy, registry, app
}

func platformDeclarations() (*object, *object, *object) {
	policy, registry, _ := declarations()
	policy.Object["spec"].(fields)["applications"] = []any{coreapi.PlatformName}
	app := declaration("Application", coreapi.PlatformName, fields{
		"version": "1.0.0", "digest": "sha256:" + strings.Repeat("a", 64),
		"package": fields{"registry": "community", "name": "releases/chomage"},
	})
	return policy, registry, app
}

func TestPlatformPublicationFollowsPolicyMode(t *testing.T) {
	policy, registry, app := platformDeclarations()
	app.Object["status"] = fields{"observedGeneration": int64(2), "conditions": []any{fields{
		"type": "Ready", "observedGeneration": int64(2), "status": "True", "reason": "Reconciled",
	}}}
	approval := &core.ConfigMap{Data: map[string]string{"community": "example.org/team", "community.credential": ""}}
	approval.Name, approval.Namespace = coreapi.RegistryApprovals, coreapi.DefaultWorkloads
	approval.Labels = map[string]string{"chomage.dev/owner": "bootstrap", "chomage.dev/instance": "11223344-5566-7788-9900-aabbccddeeff"}
	k := fake.NewClientBuilder().WithStatusSubresource(policy).WithObjects(policy, registry, app, approval).Build()
	c := reflecting(t, k, policy, app)
	key := client.ObjectKeyFromObject(policy)
	check := func(reason string) {
		t.Helper()
		next, err := c.Reconcile(t.Context(), ctrl.Request{NamespacedName: key})
		if err != nil {
			t.Fatal(err)
		}
		if err := k.Get(t.Context(), key, policy); err != nil {
			t.Fatal(err)
		}
		var state policyStatus
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(policy.Object["status"].(fields), &state); err != nil {
			t.Fatal(err)
		}
		if len(state.Applications) != 1 || state.Applications[0].Reason != reason || state.Applications[0].AvailableDigest == "" {
			t.Fatalf("unexpected platform status %+v", state)
		}
		if reason == "EditorUnavailable" && (len(state.Conditions) != 1 || state.Conditions[0].Reason != reason ||
			state.Conditions[0].Status != "False" || next.RequeueAfter <= 0 || next.RequeueAfter > time.Minute) {
			t.Fatalf("missing editor should block publication and retry: %+v, %+v", state, next)
		}
	}
	// Only Automatic should attempt publication. The fixture has no editor CA.
	check("EditorUnavailable")
	before := policy.GetResourceVersion()
	check("EditorUnavailable")
	if policy.GetResourceVersion() != before {
		t.Fatal("rewrote unchanged policy status while waiting for the editor")
	}
	c.verifyPlatform = func(context.Context, coreapi.Registry, coreapi.Application, string, []byte) error {
		return context.DeadlineExceeded
	}
	check("BundleUnverified")
	policy.Object["spec"].(fields)["mode"] = "Notify"
	if err := k.Update(t.Context(), policy); err != nil {
		t.Fatal(err)
	}
	check("UpdateAvailable")
}

func TestIndependentTargetsAndStatusConvergence(t *testing.T) {
	policy, registry, app := declarations()
	policy.Object["spec"].(fields)["applications"] = []any{"removed", "welcome"}
	app.Object["status"] = fields{"observedGeneration": int64(1), "conditions": []any{fields{"type": "Ready", "status": "True", "observedGeneration": int64(1)}}}
	approval := &core.ConfigMap{Data: map[string]string{"community": "example.org/team", "community.credential": ""}}
	approval.Name, approval.Namespace = coreapi.RegistryApprovals, coreapi.DefaultWorkloads
	approval.Labels = map[string]string{"chomage.dev/owner": "bootstrap", "chomage.dev/instance": "11223344-5566-7788-9900-aabbccddeeff"}
	k := fake.NewClientBuilder().WithStatusSubresource(policy).WithObjects(policy, registry, app, approval).Build()
	c := reflecting(t, k, policy, app)
	key := client.ObjectKeyFromObject(policy)
	check := func(reason string) {
		t.Helper()
		if result, err := c.Reconcile(t.Context(), ctrl.Request{NamespacedName: key}); err != nil || result.RequeueAfter <= 0 || result.RequeueAfter > 12*time.Hour {
			t.Fatalf("reconcile: %v %v", result, err)
		}
		if err := k.Get(t.Context(), key, policy); err != nil {
			t.Fatal(err)
		}
		var state policyStatus
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(policy.Object["status"].(fields), &state); err != nil {
			t.Fatal(err)
		}
		if state.ObservedGeneration != 2 || len(state.Applications) != 2 || state.Applications[0].Reason != "ApplicationMissing" || state.Applications[1].Reason != reason ||
			len(state.Conditions) != 1 || state.Conditions[0].Status != "False" || state.Conditions[0].Reason != "ApplicationMissing" ||
			!strings.Contains(state.Conditions[0].Message, "Application/removed") {
			t.Fatalf("unexpected status %+v", state)
		}
	}
	check("ApplicationUnknown")
	version := policy.GetResourceVersion()
	check("ApplicationUnknown")
	if policy.GetResourceVersion() != version {
		t.Fatal("rewrote unchanged status")
	}
	for _, tc := range []struct{ status, reason, want string }{
		{"Unknown", "WaitingForHelm", "ApplicationProgressing"},
		{"False", "ReleaseNotReady", "ApplicationNotReady"},
	} {
		app.Object["status"] = fields{"observedGeneration": int64(2), "conditions": []any{fields{
			"type": "Ready", "observedGeneration": int64(2), "status": tc.status, "reason": tc.reason,
		}}}
		if err := k.Update(t.Context(), app); err != nil {
			t.Fatal(err)
		}
		check(tc.want)
	}
	policy.Object["spec"].(fields)["mode"] = "Notify"
	if err := k.Update(t.Context(), policy); err != nil {
		t.Fatal(err)
	}
	check("UpdateAvailable")
	approval.Data["community"] = "different.example.org/team"
	if err := k.Update(t.Context(), approval); err != nil {
		t.Fatal(err)
	}
	check("RegistryUnapproved")
	for _, kind := range []string{"ImageRepository", "ImagePolicy"} {
		if err := k.Get(t.Context(), client.ObjectKey{Namespace: coreapi.DefaultWorkloads, Name: imagePrefix + "welcome"}, imageResource(kind)); !apierrors.IsNotFound(err) {
			t.Fatal("Registry withdrawal left an active scan", err)
		}
	}
}

func TestApprovalReadFailure(t *testing.T) {
	policy, registry, app := declarations()
	k := fake.NewClientBuilder().WithStatusSubresource(policy).WithObjects(policy, registry, app).Build()
	c := controller{Client: k, live: interceptor.NewClient(k, interceptor.Funcs{
		Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, o client.Object, opts ...client.GetOption) error {
			if _, ok := o.(*core.ConfigMap); ok {
				return context.DeadlineExceeded
			}
			return cl.Get(ctx, key, o, opts...)
		},
	})}
	key := client.ObjectKeyFromObject(policy)
	check := func(status, reason string) {
		t.Helper()
		if _, err := c.Reconcile(t.Context(), ctrl.Request{NamespacedName: key}); err != nil {
			t.Fatal(err)
		}
		if err := k.Get(t.Context(), key, policy); err != nil {
			t.Fatal(err)
		}
		var state policyStatus
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(policy.Object["status"].(fields), &state); err != nil {
			t.Fatal(err)
		}
		if len(state.Conditions) != 1 || string(state.Conditions[0].Status) != status || state.Conditions[0].Reason != reason ||
			len(state.Applications) != 1 || state.Applications[0].Reason != reason || state.Applications[0].Message == "" {
			t.Fatalf("unexpected status %+v", state)
		}
	}
	check("Unknown", "ApprovalReadFailed")
	c.live = k
	check("False", "RegistryUnapproved")
}

// A lost submit response must result in a fresh read before another attempt.
// Transports are injected to exercise the editor wire protocol without sockets.
type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestEditorTransaction(t *testing.T) {
	policy, registry, app := declarations()
	testTransaction(t, policy, registry, app)
}

func TestPlatformEditorTransaction(t *testing.T) {
	policy, registry, app := platformDeclarations()
	testTransaction(t, policy, registry, app)
}

func testTransaction(t *testing.T, policy, registry, app *object) {
	name := app.GetName()
	policy.Object["spec"].(fields)["applications"] = []any{name, "other"}
	gitPolicy := maps.Clone(policy.Object["spec"].(fields))
	gitPolicy["applications"] = []any{"other", name}
	result := observation{Name: name, AvailableVersion: "1.1.0", AvailableDigest: "sha256:" + strings.Repeat("b", 64)}
	before := app.Object["spec"].(fields)
	after := maps.Clone(before)
	after["version"], after["digest"] = result.AvailableVersion, result.AvailableDigest
	git := before
	mismatch := false
	previewGroup := coreapi.Group
	previewUnavailable := false
	submits := 0
	api := editorClient{http: &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		if req.URL.Path == "/v1/resources" {
			items := []resources.Resource[fields]{
				distribution.NewResource("Application", name, git),
				distribution.NewResource("Registry", "community", registry.Object["spec"].(fields)),
			}
			if gitPolicy != nil {
				items = append(items, distribution.NewResource("UpdatePolicy", "weekly", gitPolicy))
			}
			json.NewEncoder(w).Encode(fields{"resources": items, "revision": "base"})
			return w.Result(), nil
		}
		var tx transaction
		if json.NewDecoder(req.Body).Decode(&tx) != nil || len(tx.Operations) != 1 || tx.Base != "base" || tx.Operations[0].Identity() != distribution.ID("Application", name) ||
			!maps.Equal(tx.Operations[0].Patch, fields{"version": result.AvailableVersion, "digest": result.AvailableDigest}) {
			t.Fatal("invalid editor transaction")
		}
		switch req.URL.Path {
		case "/v1/transactions/preview":
			if previewUnavailable {
				w.WriteHeader(http.StatusServiceUnavailable)
				return w.Result(), nil
			}
			next := maps.Clone(after)
			if mismatch {
				delete(next, "package")
			}
			json.NewEncoder(w).Encode(fields{"baseRevision": "base", "approval": "approved", "changes": []any{fields{"group": previewGroup, "kind": "Application", "name": name, "before": before, "after": next}}})
		case "/v1/transactions":
			submits++
			if tx.Approval != "approved" {
				t.Fatal("missing approval")
			}
			git = after
			w.WriteHeader(http.StatusBadGateway)
		default:
			t.Fatal("unexpected editor path")
		}
		return w.Result(), nil
	})}}
	check := func(current bool, want string) {
		t.Helper()
		got := api.update(t.Context(), result, func() bool { return current }, policy, registry, app)
		if got.Reason != want || got.Message == "" || want == "PublicationUnconfirmed" && got.Status != "Unknown" {
			t.Fatalf("got %+v, expected %s", got, want)
		}
	}
	// Withdrawal in Git stops publication before Flux syncs the live policy.
	currentPolicy := gitPolicy
	gitPolicy = nil
	check(true, "WaitingForGit")
	gitPolicy = currentPolicy
	gitPolicy["applications"] = []any{"other"}
	check(true, "WaitingForGit")
	gitPolicy["applications"] = []any{"other", name}
	gitPolicy["mode"] = "Notify"
	check(true, "WaitingForGit")
	gitPolicy["mode"] = "Automatic"
	previewUnavailable = true
	check(true, "EditorUnavailable")
	previewUnavailable = false
	previewGroup = updaterapi.Group
	check(true, "PreviewMismatch")
	previewGroup = coreapi.Group
	mismatch = true
	check(true, "PreviewMismatch")
	mismatch = false
	check(false, "ObservationChanged")
	check(true, "PublicationUnconfirmed")
	check(true, "WaitingForGit")
	if submits != 1 {
		t.Fatalf("submitted %d times", submits)
	}
}

func TestPrivateRegistryDiscovery(t *testing.T) {
	policy, registry, app := declarations()
	registry.Object["spec"].(fields)["credential"] = "pull"
	approval := &core.ConfigMap{Data: map[string]string{"community": "example.org/team", "community.credential": "pull"}}
	approval.Name, approval.Namespace = coreapi.RegistryApprovals, coreapi.DefaultWorkloads
	approval.Labels = map[string]string{"chomage.dev/owner": "bootstrap", "chomage.dev/instance": "11223344-5566-7788-9900-aabbccddeeff"}
	k := fake.NewClientBuilder().WithStatusSubresource(registry, policy).WithObjects(registry, approval).Build()
	c := controller{Client: k, live: k}
	key := client.ObjectKeyFromObject(registry)
	check := func(reason string) {
		t.Helper()
		result, err := c.registryStatus(t.Context(), ctrl.Request{NamespacedName: key})
		if err != nil || result.RequeueAfter <= 0 {
			t.Fatal(err, result)
		}
		if err := k.Get(t.Context(), key, registry); err != nil {
			t.Fatal(err)
		}
		s := registry.Object["status"].(fields)
		if s["observedGeneration"] != registry.GetGeneration() || s["conditions"].([]any)[0].(fields)["reason"] != reason {
			t.Fatal(s)
		}
	}
	check("CredentialsMissing")
	login, err := coreapi.EncodeRegistryLogin(coreapi.Registry{Repository: "example.org/team", Credential: "pull"}, "fixture", []byte("synthetic"))
	if err != nil {
		t.Fatal(err)
	}
	secret := &core.Secret{Type: core.SecretTypeDockerConfigJson, Data: map[string][]byte{core.DockerConfigJsonKey: login}}
	secret.Name, secret.Namespace = coreapi.ChartSecret(registry.GetName()), coreapi.DefaultWorkloads
	secret.Labels = maps.Clone(approval.Labels)
	if err := k.Create(t.Context(), secret); err != nil {
		t.Fatal(err)
	}
	check("CredentialsInvalid")
	secret.Labels[coreapi.RegistryCredentialLabel] = "pull"
	if err := k.Update(t.Context(), secret); err != nil {
		t.Fatal(err)
	}
	check("RegistryApproved")
	version := registry.GetResourceVersion()
	check("RegistryApproved")
	if version != registry.GetResourceVersion() {
		t.Fatal("wrote an unchanged Registry status")
	}

	// Declaring a policy gives Flux a reference to the same approved
	// Secret. A transient failure reading approvals cannot revoke it.
	if err := k.Create(t.Context(), app); err != nil {
		t.Fatal(err)
	}
	if err := k.Create(t.Context(), policy); err != nil {
		t.Fatal(err)
	}
	reconcileTestPolicy(t, c, policy)
	repo := imageFor(t, k, "ImageRepository", "welcome")
	if !maps.Equal(repo.Object["spec"].(fields)["secretRef"].(fields), fields{"name": secret.Name}) {
		t.Fatal("unexpected Secret reference")
	}
	c.live = interceptor.NewClient(k, interceptor.Funcs{Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, o client.Object, opts ...client.GetOption) error {
		if _, ok := o.(*core.ConfigMap); ok {
			return context.DeadlineExceeded
		}
		return cl.Get(ctx, key, o, opts...)
	}})
	reconcileTestPolicy(t, c, policy)
	if current := imageFor(t, k, "ImageRepository", "welcome"); current.GetResourceVersion() != repo.GetResourceVersion() {
		t.Fatal("changed discovery after failed approval read")
	}
}
