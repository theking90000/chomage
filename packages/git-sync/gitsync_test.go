package gitsync

import (
	"context"
	"encoding/base64"
	"testing"

	"filippo.io/age"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/cryptography"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
)

func syncObject(name string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "git.chomage.dev/v1", "kind": "GitSync",
		"metadata": map[string]any{"name": name},
		"spec":     map[string]any{"url": "ssh://git@example.org/owner/repo.git", "branch": "main", "interval": "5m"},
	}}
}

func TestFluxRetry(t *testing.T) {
	ctx := t.Context()
	obj := syncObject("site")
	obj.SetUID("site-uid")
	obj.SetResourceVersion("1")
	api := fake.NewSimpleDynamicClient(runtime.NewScheme(), obj)
	pass := func(want base.State) {
		t.Helper()
		api.ClearActions()
		result, err := (reconciler{}).reconcile(ctx, api)
		if err != nil || result.State != want {
			t.Fatalf("want %v, got %+v, %v", want, result, err)
		}
		if want != base.Pending {
			for _, action := range api.Actions() {
				if action.GetVerb() != "get" && action.GetVerb() != "list" {
					t.Fatalf("unexpected %s on %s", action.GetVerb(), action.GetResource())
				}
			}
		}
	}

	// Flux may still be installing, so the API itself can be missing.
	api.PrependReactor("get", "gitrepositories", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewGenericServerResponse(404, "get", repositories.GroupResource(), "site", "", 0, true)
	})
	pass(base.Blocked)
	api.ReactionChain = api.ReactionChain[1:]
	pass(base.Pending)
	pass(base.Pending)
	pass(base.Converged)

	repos := api.Resource(repositories).Namespace(namespace)
	source, err := repos.Get(ctx, "site", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec := source.Object["spec"].(map[string]any)
	if !metav1.IsControlledBy(source, obj) || spec["url"] != "ssh://git@example.org/owner/repo.git" ||
		spec["ref"].(map[string]any)["branch"] != "main" || spec["secretRef"] != nil || spec["interval"] != "5m" {
		t.Fatalf("unexpected GitRepository: %v", source)
	}
	apps := api.Resource(kustomizations).Namespace(namespace)
	app, err := apps.Get(ctx, "site", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec = app.Object["spec"].(map[string]any)
	ref := spec["sourceRef"].(map[string]any)
	if !metav1.IsControlledBy(app, obj) || ref["kind"] != "GitRepository" || ref["name"] != "site" ||
		spec["prune"] != true || spec["deletionPolicy"] != "Orphan" ||
		spec["retryInterval"] != "5m" || spec["wait"] != false || spec["path"] != "./" {
		t.Fatalf("unexpected Kustomization: %v", app)
	}
	app.Object["status"] = map[string]any{"conditions": []any{map[string]any{
		"type": "Ready", "status": "False", "reason": "ReconciliationFailed", "message": "no matches for kind Example",
	}}}
	if _, err := apps.Update(ctx, app, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Converged)

	// Upgrade the previously generated Kustomization in place.
	spec["prune"] = false
	delete(spec, "deletionPolicy")
	if _, err := apps.Update(ctx, app, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Pending)
	pass(base.Converged)
	app, err = apps.Get(ctx, "site", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec = app.Object["spec"].(map[string]any)
	if spec["prune"] != true || spec["deletionPolicy"] != "Orphan" {
		t.Fatalf("unexpected policy after upgrade: %v", spec)
	}

	spec["suspend"] = true
	if _, err := apps.Update(ctx, app, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Pending)
	pass(base.Converged)
	source.SetOwnerReferences(nil)
	if _, err := repos.Update(ctx, source, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Blocked)

	// A conflict in one declaration must not prevent another from progressing.
	other := syncObject("independent")
	other.SetUID("other-uid")
	other.SetResourceVersion("1")
	if _, err := api.Resource(syncs).Create(ctx, other, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Pending)
	pass(base.Pending)
	pass(base.Blocked)
	if _, err := apps.Get(ctx, "independent", metav1.GetOptions{}); err != nil {
		t.Fatal(err)
	}
}

type inventory struct{ ctx context.Context }

func (i *inventory) Reconcile(ctx context.Context) (base.Result, error) {
	i.ctx = ctx
	return base.Result{State: base.Converged}, nil
}

func TestCredentials(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	// Use real definitions and age decryption. The local API does not serve
	// Secrets or Flux, so observe those writes with a dynamic client.
	var host server.Reconciler
	defer host.Destroy()
	var store inventory
	tree := compose.Sequential{compose.Group{credentials.New(), New()}, &store}
	for _, want := range []base.State{base.Pending, base.Converged} {
		result, err := host.Reconcile(server.WithChild(t.Context(), tree))
		if err != nil || result.State != want {
			t.Fatalf("expected %v, got %+v, %v", want, result, err)
		}
	}
	ctx := store.ctx
	client, err := resources.ClientFromContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	obj := syncObject("private")
	spec := obj.Object["spec"].(map[string]any)
	spec["credentials"] = "deploy"
	spec["url"] = "https://example.org/repo"
	if _, err := client.Resource(syncs).Create(ctx, obj, metav1.CreateOptions{}); !apierrors.IsInvalid(err) {
		t.Fatal("expected invalid URL to be rejected")
	}
	spec["url"] = "ssh://git@example.org:2222/owner/repo.git"
	obj, err = client.Resource(syncs).Create(ctx, obj, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	r := reconciler{}
	api := fake.NewSimpleDynamicClient(runtime.NewScheme(), obj)
	pass := func(want base.State) {
		t.Helper()
		result, err := r.reconcile(ctx, api)
		if err != nil || result.State != want {
			t.Fatalf("want %v, got %+v, %v", want, result, err)
		}
	}
	// An unavailable identity blocks only the declaration that needs it.
	public := syncObject("public")
	public.SetUID("public-uid")
	public.SetResourceVersion("1")
	if _, err := api.Resource(syncs).Create(ctx, public, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Pending)
	pass(base.Pending)
	pass(base.Blocked)
	if _, err := api.Resource(kustomizations).Namespace(namespace).Get(ctx, "public", metav1.GetOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := api.Resource(repositories).Namespace(namespace).Get(ctx, "private", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("private sync proceeded without credentials")
	}
	ctx = credentials.WithIdentities(ctx, id)
	pass(base.Blocked)

	creds := client.Resource(schema.GroupVersionResource{Group: "credentials.chomage.dev", Version: "v1", Resource: "credentials"})
	cred := &unstructured.Unstructured{}
	cred.SetAPIVersion("credentials.chomage.dev/v1")
	cred.SetKind("Credential")
	cred.SetName("deploy")
	for _, key := range []string{"first", "rotated"} {
		raw, err := cryptography.Encrypt([]byte("identity: "+key+"\nknown_hosts: example.org\n"), id.Recipient())
		if err != nil {
			t.Fatal(err)
		}
		cred.Object["spec"] = map[string]any{"encrypted": base64.StdEncoding.EncodeToString(raw)}
		if cred.GetUID() == "" {
			cred, err = creds.Create(ctx, cred, metav1.CreateOptions{})
		} else {
			cred, err = creds.Update(ctx, cred, metav1.UpdateOptions{})
		}
		if err != nil {
			t.Fatal(err)
		}
		pass(base.Pending)
		if key == "first" {
			pass(base.Pending)
			pass(base.Pending)
		}
		pass(base.Converged)
		repo, err := api.Resource(repositories).Namespace(namespace).Get(ctx, "private", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		name, _, _ := unstructured.NestedString(repo.Object, "spec", "secretRef", "name")
		secret, err := api.Resource(secrets).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		data, _, _ := unstructured.NestedStringMap(secret.Object, "data")
		if !metav1.IsControlledBy(secret, obj) || data["identity"] != base64.StdEncoding.EncodeToString([]byte(key)) || data["known_hosts"] == "" {
			t.Fatal("missing or stale SSH data")
		}
	}
	ctx = store.ctx
	pass(base.Blocked)
	unstructured.RemoveNestedField(obj.Object, "spec", "credentials")
	if _, err := api.Resource(syncs).Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Pending)
	pass(base.Pending)
	pass(base.Converged)
	if _, err := api.Resource(secrets).Namespace(namespace).Get(ctx, "git-sync-"+string(obj.GetUID()), metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("SSH key retained after withdrawal")
	}
}
