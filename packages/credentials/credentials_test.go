package credentials

import (
	"bytes"
	"context"
	"crypto/rand"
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
	var host server.Reconciler
	defer host.Destroy()
	read := consumer(func(ctx context.Context) { testResolve(t, ctx) })
	ctx := base.WithEnvironment(t.Context(), compose.Sequential{New(), read})
	for _, want := range []base.State{base.Pending, base.Converged} {
		got, err := host.Reconcile(ctx)
		if err != nil || got.State != want {
			t.Fatalf("definition: want %v, got %+v, %v", want, got, err)
		}
	}
}

func testResolve(t *testing.T, ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ref := Ref{Name: "token"}
	other := Ref{Name: "copy"}
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pin := key.Recipient().String()
	recipients := cryptography.Recipients{Scope: "test", Pins: []string{pin}}
	// Allow both names so copying ciphertext must fail inside the envelope.
	allowed := []cryptography.Binding{
		cryptography.NamedBinding(recipients.Scope, Purpose, ref.Name),
		cryptography.NamedBinding(recipients.Scope, Purpose, other.Name),
	}
	opener, err := cryptography.LoadOpener(ctx, recipients.Scope, pin, allowed,
		func(context.Context) ([]byte, error) { return []byte(key.String()), nil })
	if err != nil {
		t.Fatal(err)
	}
	defer opener.Close()

	check := func(r Ref, want []byte, wantErr error) {
		t.Helper()
		value, err := Resolve(ctx, r, opener)
		defer clear(value)
		if !errors.Is(err, wantErr) || !bytes.Equal(value, want) {
			t.Fatalf("unexpected resolution of %s: %v", r.Name, err)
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

	first := []byte(rand.Text())
	sealed, err := Seal(ctx, ref, first, recipients)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := create(ref.Name, sealed)
	if err != nil {
		t.Fatal(err)
	}
	check(ref, first, nil)
	if _, err := create(other.Name, sealed); err != nil {
		t.Fatal(err)
	}
	check(other, nil, cryptography.ErrInvalid)

	// A repeated read sees rotation without any intervening controller pass.
	rotate := func(value []byte, recipient cryptography.Recipients) {
		t.Helper()
		encrypted, err := Seal(ctx, ref, value, recipient)
		if err != nil {
			t.Fatal(err)
		}
		obj.Object["spec"] = map[string]any{"encrypted": encrypted}
		obj, err = client.Update(ctx, obj, metav1.UpdateOptions{})
		if err != nil {
			t.Fatal(err)
		}
	}
	wrong, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	second := []byte(rand.Text())
	rotate(second, cryptography.Recipients{Scope: recipients.Scope, Pins: []string{wrong.Recipient().String()}})
	check(ref, nil, cryptography.ErrInvalid)
	rotate(second, recipients)
	check(ref, second, nil)
	opener.Close()
	check(ref, nil, cryptography.ErrLocked)
	if err := client.Delete(ctx, ref.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	check(ref, nil, fs.ErrNotExist)
}
