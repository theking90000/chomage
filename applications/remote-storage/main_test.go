package main

import (
	"context"
	"os"
	"testing"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic/fake"
)

func remote() *object {
	return &object{Object: fields{"apiVersion": "storage.chomage.dev/v1", "kind": "RcloneRemote", "metadata": fields{"name": "cloud"}, "spec": fields{"remote": "s3", "credentialRef": fields{"name": "conf"}}}}
}
func offer(name, policy string) *object {
	return &object{Object: fields{"apiVersion": "storage.chomage.dev/v1", "kind": "RemoteStorageClass", "metadata": fields{"name": name}, "spec": fields{"remoteRef": fields{"name": "cloud"}, "basePath": "bucket/media", "pathPolicy": policy, "cacheMode": "writes"}}}
}

type inventory struct{ ctx context.Context }

func (i *inventory) Reconcile(ctx context.Context) (base.Result, error) {
	i.ctx = ctx
	return base.Result{State: base.Converged}, nil
}

func TestAdmission(t *testing.T) {
	if testing.Short() {
		t.Skip("embedded API")
	}
	var host server.Reconciler
	defer host.Destroy()
	var inv inventory
	ctx := server.WithChild(t.Context(), compose.Group{resources.Definitions(os.DirFS("chart/crds")), &inv})
	for _, want := range []base.State{base.Pending, base.Converged} {
		if res, err := host.Reconcile(ctx); err != nil || res.State != want {
			t.Fatal(res, err)
		}
	}
	client, err := resources.ClientFromContext(inv.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Resource(remotes).Create(ctx, remote(), meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	api := client.Resource(offers)
	for _, path := range []string{"", "../other", "a/..", "/root", "a//b", "a/${pv.metadata.name}", "a "} {
		o := offer("archive", "Shared")
		o.Object["spec"].(fields)["basePath"] = path
		if _, err := api.Create(ctx, o, meta.CreateOptions{}); !apierrors.IsInvalid(err) {
			t.Fatal(path, err)
		}
	}
	if _, err := api.Create(ctx, offer("archive", "Other"), meta.CreateOptions{}); !apierrors.IsInvalid(err) {
		t.Fatal(err)
	}
	o, err := api.Create(ctx, offer("archive", "PerClaim"), meta.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	o.Object["spec"].(fields)["pathPolicy"] = "Shared"
	if _, err := api.Update(ctx, o, meta.UpdateOptions{}); !apierrors.IsInvalid(err) {
		t.Fatal("mutable class", err)
	}
}

func TestPublication(t *testing.T) {
	ctx := t.Context()
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[resource]string{remotes: "RcloneRemoteList", offers: "RemoteStorageClassList"})
	c := reconciler{client, "test"}
	run := func(want base.State) {
		t.Helper()
		r, err := c.Reconcile(ctx)
		if err != nil || r.State != want {
			t.Fatal(r, err)
		}
	}
	r := remote()
	r.SetUID("one")
	if _, err := client.Resource(remotes).Create(ctx, r, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	for name, policy := range map[string]string{"media": "Shared", "archive": "PerClaim"} {
		o := offer(name, policy)
		o.SetUID(types.UID(name))
		if _, err := client.Resource(offers).Create(ctx, o, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	run(base.Pending)
	run(base.Pending)
	run(base.Blocked)
	sc := client.Resource(classes)
	if _, err := sc.Get(ctx, "media", meta.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("premature class", err)
	}
	api := client.Resource(secrets).Namespace("test")
	s, err := api.Get(ctx, "rclone-one", meta.GetOptions{})
	if err != nil || s.GetAnnotations()[annotation] != "conf" || s.Object["data"] != nil {
		t.Fatal(s, err)
	}
	s.Object["data"] = fields{"configData": "YWJj"}
	if _, err := api.Update(ctx, s, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	run(base.Pending)
	run(base.Pending)
	client.ClearActions()
	run(base.Converged)
	for _, action := range client.Actions() {
		if action.GetVerb() != "get" && action.GetVerb() != "list" {
			t.Fatal(action)
		}
	}
	for name, path := range map[string]string{"archive": "bucket/media/${pv.metadata.name}", "media": "bucket/media"} {
		o, err := sc.Get(ctx, name, meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		params := o.Object["parameters"].(fields)
		if params["remotePath"] != path || params["remote"] != "s3" ||
			params["vfs-cache-mode"] != "writes" || params["configData"] != nil ||
			params["csi.storage.k8s.io/node-publish-secret-name"] != "rclone-one" ||
			params["csi.storage.k8s.io/node-publish-secret-namespace"] != "test" ||
			o.Object["reclaimPolicy"] != "Retain" || o.Object["provisioner"] != driver {
			t.Fatal(o)
		}
	}
	o, err := sc.Get(ctx, "archive", meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	o.SetOwnerReferences(nil)
	if _, err := sc.Update(ctx, o, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	run(base.Pending)
	run(base.Blocked)
	if err := sc.Delete(ctx, "archive", meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	run(base.Pending)
	run(base.Pending)
	run(base.Converged)

	// An unrelated Secret cannot become a configuration source.
	s.SetOwnerReferences(nil)
	if _, err := api.Update(ctx, s, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	run(base.Pending)
	run(base.Blocked)
	live, err := client.Resource(remotes).Get(ctx, "cloud", meta.GetOptions{})
	if err != nil || condition(live)["reason"] != "CredentialConflict" {
		t.Fatal(live, err)
	}
	if err := api.Delete(ctx, "rclone-one", meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	run(base.Pending)
	replacement, err := api.Get(ctx, "rclone-one", meta.GetOptions{})
	if err != nil || !meta.IsControlledBy(replacement, r) || replacement.Object["data"] != nil {
		t.Fatal(replacement, err)
	}
}
