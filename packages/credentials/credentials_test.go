package credentials

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io/fs"
	"testing"
	"time"

	"filippo.io/age"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/cryptography"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
)

type consumer func(context.Context)

func (f consumer) Reconcile(ctx context.Context) (base.Result, error) {
	f(ctx)
	return base.Result{State: base.Converged}, nil
}

func TestCredential(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	var host server.Reconciler
	defer host.Destroy()
	read := consumer(func(ctx context.Context) { testResolve(t, ctx, key.Recipient()) })
	ctx := WithIdentities(t.Context(), key)
	ctx = server.WithChild(ctx, compose.Sequential{New(), read})
	for _, want := range []base.State{base.Pending, base.Converged} {
		got, err := host.Reconcile(ctx)
		if err != nil || got.State != want {
			t.Fatalf("definition: want %v, got %+v, %v", want, got, err)
		}
	}
}

func testResolve(t *testing.T, ctx context.Context, recipient age.Recipient) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ref := Ref{Name: "token"}
	other := Ref{Name: "renamed"}
	check := func(r Ref, want []byte, wantErr error) {
		t.Helper()
		value, err := Resolve(ctx, r)
		defer clear(value)
		if !errors.Is(err, wantErr) || !bytes.Equal(value, want) {
			t.Fatalf("unexpected resolution of %s: %v", r.Name, err)
		}
		if wantErr == fs.ErrNotExist && err.Error() != "Credential/"+r.Name+" is missing from the current inventory" {
			t.Fatalf("unexpected missing credential message: %v", err)
		}
	}
	client := api.Resource(credentials)
	create := func(name, encrypted string) (*unstructured.Unstructured, error) {
		return client.Create(ctx, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "credentials.chomage.dev/v1", "kind": "Credential",
			"metadata": map[string]any{"name": name}, "spec": map[string]any{"encrypted": encrypted},
		}}, metav1.CreateOptions{})
	}
	check(ref, nil, fs.ErrNotExist)
	if _, err := create(ref.Name, "plaintext"); !apierrors.IsInvalid(err) {
		t.Fatal("expected the API to reject plaintext")
	}

	first := []byte("token\nline one\n\x00\xff\n")
	sealed, err := cryptography.Encrypt(first, recipient)
	if err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString(sealed)
	obj, err := create(ref.Name, encoded)
	if err != nil {
		t.Fatal(err)
	}
	if value, err := Resolve(WithIdentities(ctx), ref); err == nil || value != nil {
		t.Fatal("cleared context retained decryption access")
	}
	check(ref, first, nil)
	if _, err := create(other.Name, encoded); err != nil {
		t.Fatal(err)
	}
	check(other, first, nil)

	// A repeated read sees rotation without any intervening controller pass.
	rotate := func(value []byte, recipient age.Recipient) {
		t.Helper()
		encrypted, err := cryptography.Encrypt(value, recipient)
		if err != nil {
			t.Fatal(err)
		}
		obj.Object["spec"] = map[string]any{"encrypted": base64.StdEncoding.EncodeToString(encrypted)}
		obj, err = client.Update(ctx, obj, metav1.UpdateOptions{})
		if err != nil {
			t.Fatal(err)
		}
	}
	wrong, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	second := []byte("rotated")
	rotate(second, wrong.Recipient())
	check(ref, nil, ErrNoMatchingIdentity)
	rotate(second, recipient)
	check(ref, second, nil)
	if err := client.Delete(ctx, ref.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	check(ref, nil, fs.ErrNotExist)
}
