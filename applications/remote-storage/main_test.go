package main

import (
	"context"
	"encoding/base64"
	"errors"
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
	ktesting "k8s.io/client-go/testing"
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
	s.Object["data"] = fields{"configData": base64.StdEncoding.EncodeToString([]byte("[s3]\ntype = s3\n"))}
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

func TestRemoteLifecycle(t *testing.T) {
	ctx := t.Context()
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[resource]string{remotes: "RcloneRemoteList", offers: "RemoteStorageClassList"})
	c := reconciler{client, "test"}
	settle := func(want base.State) {
		t.Helper()
		for range 6 {
			result, err := c.Reconcile(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if result.State == base.Pending {
				continue
			}
			if result.State != want {
				t.Fatal(result)
			}
			return
		}
		t.Fatal("controller did not settle")
	}
	add := func(name, uid, credential, section string) {
		t.Helper()
		obj := remote()
		obj.SetName(name)
		obj.SetUID(types.UID(uid))
		obj.Object["spec"] = fields{"remote": section, "credentialRef": fields{"name": credential}}
		if _, err := client.Resource(remotes).Create(ctx, obj, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	deliver := func(uid, content string) {
		t.Helper()
		api := client.Resource(secrets).Namespace("test")
		s, err := api.Get(ctx, "rclone-"+uid, meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		s.Object["data"] = fields{"configData": base64.StdEncoding.EncodeToString([]byte(content))}
		if _, err = api.Update(ctx, s, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(name string) {
		t.Helper()
		if err := client.Resource(remotes).Delete(ctx, name, meta.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	checkClass := func(name, secret string) {
		t.Helper()
		obj, err := client.Resource(classes).Get(ctx, name, meta.GetOptions{})
		if secret == "" && apierrors.IsNotFound(err) {
			return
		}
		if err != nil || secret == "" || field(obj, "parameters", publishSecret) != secret {
			t.Fatalf("expected %s to reference %q, got %v %v", name, secret, obj, err)
		}
	}
	reason := func(name, want string) {
		t.Helper()
		obj, err := client.Resource(remotes).Get(ctx, name, meta.GetOptions{})
		if err != nil || condition(obj)["reason"] != want {
			t.Fatal(name, want, err, obj)
		}
	}
	for name, target := range map[string]string{"media": "cloud", "archive": "other"} {
		o := offer(name, "Shared")
		o.SetUID(types.UID(name))
		o.Object["spec"].(fields)["remoteRef"] = fields{"name": target}
		if _, err := client.Resource(offers).Create(ctx, o, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	const file = "[s3]\ntype = s3\n[wrapped]\ntype = crypt\nremote = s3:bucket\n"
	add("cloud", "one", "conf", "s3")
	settle(base.Blocked)
	deliver("one", file)
	settle(base.Blocked)
	checkClass("media", "rclone-one")
	// Duplicate selections are visible even before the second Secret arrives.
	add("other", "two", "second", "s3")
	settle(base.Blocked)
	reason("cloud", "RemoteNameConflict")
	reason("other", "RemoteNameConflict")
	checkClass("media", "")
	checkClass("archive", "")
	remove("other")
	add("other", "three", "second", "photos")
	settle(base.Blocked)
	deliver("three", "[photos]\ntype = s3\n[wrapped]\ntype = sftp\n")
	settle(base.Blocked)
	reason("cloud", "RemoteNameConflict")
	reason("other", "RemoteNameConflict")
	checkClass("media", "")
	deliver("three", "[photos]\ntype = s3\n")
	settle(base.Converged)
	checkClass("media", "rclone-one")
	checkClass("archive", "rclone-three")
	// Rotation may remove the selected section.
	deliver("three", "[changed]\ntype = s3\n")
	settle(base.Blocked)
	reason("other", "InvalidConfiguration")
	checkClass("archive", "")
	checkClass("media", "rclone-one")
	remove("other")
	add("other", "four", "conf", "wrapped")
	settle(base.Blocked)
	deliver("four", file)
	settle(base.Converged)
	checkClass("archive", "rclone-four")
	// The two remotes select distinct sections in one file. A rotation
	// updates their Secret objects independently, even when names stay put.
	const rotated = file + "password = changed\n"
	deliver("four", rotated)
	settle(base.Blocked)
	reason("cloud", "CredentialRotating")
	reason("other", "CredentialRotating")
	checkClass("media", "")
	checkClass("archive", "")
	deliver("one", rotated)
	settle(base.Converged)
	checkClass("media", "rclone-one")
	checkClass("archive", "rclone-four")

	// A read failure for one Secret must not prevent certain withdrawals
	// or cause deletion of that remote's existing class.
	unavailable := false
	client.PrependReactor("get", "secrets", func(action ktesting.Action) (bool, runtime.Object, error) {
		if unavailable && action.(ktesting.GetAction).GetName() == "rclone-four" {
			return true, nil, errors.New("temporary read failure")
		}
		return false, nil, nil
	})
	partial := func() {
		t.Helper()
		if _, err := c.Reconcile(ctx); err == nil {
			t.Fatal("lost Secret read failure")
		}
		reason("other", "ObservationFailed")
		checkClass("archive", "rclone-four")
		checkClass("media", "")
	}
	unavailable = true
	remove("cloud")
	partial()
	add("cloud", "five", "conf", "s3")
	partial()
	deliver("five", rotated)
	partial()
	reason("cloud", "InventoryIncomplete")
	unavailable = false
	settle(base.Converged)
	checkClass("media", "rclone-five")
	// Recreate between passes, with a pre-delivered new Secret.
	remove("cloud")
	add("cloud", "six", "conf", "s3")
	obj, err := client.Resource(remotes).Get(ctx, "cloud", meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.observe(ctx, obj); err != nil {
		t.Fatal(err)
	}
	deliver("six", rotated)
	settle(base.Converged)
	checkClass("media", "rclone-six")
	// Withdrawal must leave foreign classes alone.
	sc, err := client.Resource(classes).Get(ctx, "media", meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	sc.SetOwnerReferences(nil)
	if _, err = client.Resource(classes).Update(ctx, sc, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	remove("cloud")
	settle(base.Blocked)
	checkClass("media", "rclone-six")
	for _, action := range client.Actions() {
		if action.GetResource().Resource == "persistentvolumes" {
			t.Fatal("unexpected PV operation", action)
		}
	}
}
