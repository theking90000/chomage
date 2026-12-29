package gitsync

import (
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
)

func TestPublish(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	var local, cluster server.Reconciler
	defer local.Destroy()
	defer cluster.Destroy()
	var source, target inventory
	install := func(host *server.Reconciler, store *inventory, defs ...base.Reconciler) {
		t.Helper()
		tree := compose.Sequential{compose.Group(defs), store}
		for range 3 {
			result, err := host.Reconcile(server.WithChild(t.Context(), tree))
			if err != nil || result.State == base.Blocked || result.State == base.Unknown {
				t.Fatalf("install: %+v %v", result, err)
			}
			if result.State == base.Converged {
				return
			}
		}
		t.Fatal("definitions did not settle")
	}
	install(&local, &source, Resources(), credentials.New())
	install(&cluster, &target)
	config, err := resources.KubeconfigFromContext(target.ctx)
	if err != nil {
		t.Fatal(err)
	}
	ctx := kubernetes.WithKubeconfig(source.ctx, config)
	from, err := resources.ClientFromContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	to, err := resources.ClientFromContext(target.ctx)
	if err != nil {
		t.Fatal(err)
	}
	publisher := Publish()
	pass := func(want base.State) {
		t.Helper()
		got, err := publisher.Reconcile(ctx)
		if err != nil || got.State != want {
			t.Fatalf("want %v, got %+v %v", want, got, err)
		}
	}
	pass(base.Converged)
	obj := syncObject("site")
	obj.Object["spec"].(map[string]any)["credentials"] = "deploy"
	if _, err := from.Resource(syncs).Create(ctx, obj, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Blocked) // Missing from the source inventory.
	creds := schema.GroupVersionResource{Group: "credentials.chomage.dev", Version: "v1", Resource: "credentials"}
	const encrypted = "YWdlLWVuY3J5cHRpb24ub3JnL3YxCg=="
	for _, name := range []string{"deploy", "unrelated"} {
		c := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "credentials.chomage.dev/v1", "kind": "Credential",
			"metadata": map[string]any{"name": name},
			"spec":     map[string]any{"encrypted": encrypted},
		}}
		if _, err := from.Resource(creds).Create(ctx, c, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	pass(base.Unknown) // Credential API unavailable.
	install(&cluster, &target, credentials.New())
	pass(base.Pending)
	pass(base.Unknown) // GitSync API unavailable.
	list, err := to.Resource(creds).List(ctx, metav1.ListOptions{})
	if err != nil || len(list.Items) != 1 || list.Items[0].GetName() != "deploy" || list.Items[0].Object["spec"].(map[string]any)["encrypted"] != encrypted {
		t.Fatalf("expected only the encrypted deploy credential: %v", err)
	}
	install(&cluster, &target, credentials.New(), Resources())
	pass(base.Pending)
	pass(base.Converged)
	live, err := to.Resource(syncs).Get(ctx, "site", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	live.Object["spec"].(map[string]any)["branch"] = "drift"
	if _, err := to.Resource(syncs).Update(ctx, live, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Pending)
	pass(base.Converged)
	live, err = to.Resource(syncs).Get(ctx, "site", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	live.SetAnnotations(nil)
	live.Object["spec"].(map[string]any)["branch"] = "external"
	if _, err := to.Resource(syncs).Update(ctx, live, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Blocked)
	if err := from.Resource(syncs).Delete(ctx, "site", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Converged)
	if _, err := to.Resource(syncs).Get(ctx, "site", metav1.GetOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := from.Resource(syncs).Create(ctx, syncObject("public"), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass(base.Pending)
	pass(base.Converged)
	if _, err := to.Resource(creds).Get(ctx, "public", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("unexpected public credential")
	}
}
