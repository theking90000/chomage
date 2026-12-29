package identity

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"testing"
	"time"

	"filippo.io/age"
	"filippo.io/age/armor"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/cryptography"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
	"github.com/theking90000/chomage/runner"
)

type observer struct{ ctx context.Context }

func (o *observer) Reconcile(ctx context.Context) (base.Result, error) {
	o.ctx = ctx
	return base.Result{State: base.Converged}, nil
}

func TestIdentityScopeAndRotation(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	var host server.Reconciler
	defer host.Destroy()
	var child, sibling observer
	ctx = server.WithChild(ctx, compose.Group{credentials.New(), New(&child), &sibling})
	run := func(want base.State) {
		t.Helper()
		child.ctx = nil
		result, err := runner.Run(ctx, &host)
		if err != nil || result.State != want {
			t.Fatalf("want %v, got %+v, %v", want, result, err)
		}
	}
	run(base.Converged)
	api, err := resources.ClientFromContext(sibling.ctx)
	check(err)
	key, err := age.GenerateHybridIdentity()
	check(err)
	ref := credentials.Ref{Name: "token"}
	sealed, err := cryptography.Encrypt([]byte("value"), key.Recipient())
	check(err)
	create := func(kind, name string, spec map[string]any) *unstructured.Unstructured {
		t.Helper()
		resource := identities
		if kind == "Credential" {
			resource.Resource = "credentials"
		}
		obj, err := api.Resource(resource).Create(ctx, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": resource.GroupVersion().String(), "kind": kind, "metadata": map[string]any{"name": name}, "spec": spec,
		}}, metav1.CreateOptions{})
		check(err)
		return obj
	}
	create("Credential", ref.Name, map[string]any{"encrypted": base64.StdEncoding.EncodeToString(sealed)})
	pw, err := age.NewScryptRecipient("test passphrase")
	check(err)
	pw.SetWorkFactor(10)
	var armored bytes.Buffer
	out := armor.NewWriter(&armored)
	w, err := age.Encrypt(out, pw)
	check(err)
	_, err = w.Write([]byte(key.String()))
	check(err)
	check(w.Close())
	check(out.Close())
	obj := create("Identity", "operator", map[string]any{"encryptionMode": "passphrase", "identity": armored.String()})
	create("Identity", "recovery", map[string]any{"encryptionMode": "passphrase", "identity": armored.String()})
	t.Setenv("CHOMAGE_IDENTITY_recovery", "")
	t.Setenv("CHOMAGE_IDENTITY_operator", "test passphrase")
	run(base.Converged)
	t.Setenv("CHOMAGE_IDENTITY_recovery", "wrong")
	t.Setenv("CHOMAGE_IDENTITY_operator", "wrong")
	run(base.Converged)
	value, err := credentials.Resolve(child.ctx, ref)
	check(err)
	if string(value) != "value" {
		t.Fatal("child did not receive the unlocked identity")
	}
	if _, err := credentials.Resolve(sibling.ctx, ref); err == nil {
		t.Fatal("sibling received the child's identity")
	}

	// The mounted key replaces inherited access, even after rotation.
	path := t.TempDir() + "/identity"
	var pod observer
	mount := Mounted(path, &pod)
	check(os.WriteFile(path, []byte(key.String()), 0600))
	_, err = mount.Reconcile(sibling.ctx)
	check(err)
	_, err = credentials.Resolve(pod.ctx, ref)
	check(err)
	other, err := age.GenerateHybridIdentity()
	check(err)
	check(os.WriteFile(path, []byte(other.String()), 0600))
	_, err = mount.Reconcile(child.ctx)
	check(err)
	if _, err := credentials.Resolve(pod.ctx, ref); err == nil {
		t.Fatal("rotated mount retained previous or inherited access")
	}
	pod.ctx = nil
	check(os.WriteFile(path, []byte("invalid"), 0600))
	result, err := mount.Reconcile(child.ctx)
	check(err)
	if result.State != base.Blocked || pod.ctx != nil {
		t.Fatal("invalid mount did not block the child")
	}

	// A missing or malformed optional key grants no access. A later projection
	// takes effect without restarting, and removal drops access on the next pass.
	optional := OptionalMounted(path, &pod)
	for _, value := range []string{"invalid", key.String(), ""} {
		if value == "" {
			check(os.Remove(path))
		} else {
			check(os.WriteFile(path, []byte(value), 0600))
		}
		pod.ctx = nil
		result, err := optional.Reconcile(child.ctx)
		check(err)
		if pod.ctx == nil || result.State != base.Converged {
			t.Fatal("optional mount blocked the child")
		}
		_, err = credentials.Resolve(pod.ctx, ref)
		if (err == nil) != (value == key.String()) {
			t.Fatal("unexpected access after mount change")
		}
	}

	// A changed declaration cannot reuse the previous unlock.
	obj.Object["spec"] = map[string]any{"encryptionMode": "passphrase", "identity": "invalid"}
	obj, err = api.Resource(identities).Update(ctx, obj, metav1.UpdateOptions{})
	check(err)
	run(base.Blocked)
	if child.ctx != nil {
		t.Fatal("passed stale access to the child")
	}
	obj.Object["spec"] = map[string]any{"encryptionMode": "none", "identity": key.String()}
	_, err = api.Resource(identities).Update(ctx, obj, metav1.UpdateOptions{})
	check(err)
	run(base.Converged)
	_, err = credentials.Resolve(child.ctx, ref)
	check(err)
	check(api.Resource(identities).Delete(ctx, "operator", metav1.DeleteOptions{}))
	run(base.Converged)
	if _, err := credentials.Resolve(child.ctx, ref); err == nil {
		t.Fatal("removed identity retained access")
	}
}
