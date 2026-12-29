package secrets

import (
	"context"
	"encoding/base64"
	"testing"

	"filippo.io/age"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/cryptography"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
	"github.com/theking90000/chomage/runner"
)

type testPass func(context.Context)

func (f testPass) Reconcile(ctx context.Context) (base.Result, error) {
	f(ctx)
	return base.Result{State: base.Converged}, nil
}

func TestRotateAndRepair(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	var host server.Reconciler
	defer host.Destroy()
	ctx := server.WithChild(t.Context(), compose.Sequential{credentials.New(), testPass(func(ctx context.Context) {
		inventory, err := resources.ClientFromContext(ctx)
		if err != nil {
			t.Fatal(err)
		}
		key, err := age.GenerateX25519Identity()
		if err != nil {
			t.Fatal(err)
		}
		other, err := age.GenerateX25519Identity()
		if err != nil {
			t.Fatal(err)
		}
		ctx = credentials.WithIdentities(ctx, key)
		api := inventory.Resource(schema.GroupVersionResource{Group: "credentials.chomage.dev", Version: "v1", Resource: "credentials"})
		encode := func(v string) string { return base64.StdEncoding.EncodeToString([]byte(v)) }
		write := func(name, value string, id *age.X25519Identity) {
			encrypted, err := cryptography.Encrypt([]byte(value), id.Recipient())
			if err != nil {
				t.Fatal(err)
			}
			obj := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "credentials.chomage.dev/v1", "kind": "Credential", "metadata": map[string]any{"name": name}, "spec": map[string]any{"encrypted": encode(string(encrypted))}}}
			if _, err = api.Apply(ctx, name, obj, metav1.ApplyOptions{FieldManager: "test"}); err != nil {
				t.Fatal(err)
			}
		}
		write("mine", "first", key)
		write("theirs", "inaccessible", other)
		secret := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Secret", "data": map[string]any{"foreign": encode("keep"), "extra": encode("helm")}}}
		secret.SetName("consumer")
		secret.SetNamespace("default")
		secret.SetAnnotations(map[string]string{prefix + "identity": "mine", prefix + "foreign": "theirs"})
		client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{secrets: "SecretList"}, secret)
		target := client.Resource(secrets).Namespace("default")
		verify := func(state base.State, want string) *unstructured.Unstructured {
			t.Helper()
			client.ClearActions()
			result, err := reconcile(ctx, client)
			if err != nil || result.State != state {
				t.Fatalf("got %+v %v", result, err)
			}
			if state == base.Converged && len(client.Actions()) != 1 {
				t.Fatal("unexpected write")
			}
			live, err := target.Get(ctx, "consumer", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			data, _, _ := unstructured.NestedStringMap(live.Object, "data")
			if data["identity"] != encode(want) || data["extra"] != encode("helm") || data["foreign"] != encode("keep") {
				t.Fatal("wrong Secret data")
			}
			return live
		}
		verify(base.Pending, "first")
		verify(base.Converged, "first")
		write("mine", "second", key)
		live := verify(base.Pending, "second")
		unstructured.SetNestedField(live.Object, encode("drift"), "data", "identity")
		if _, err := target.Update(ctx, live, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		verify(base.Pending, "second")
		verify(base.Converged, "second")

		// A Docker pull Secret must already have valid JSON at creation.
		pull := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "v1", "kind": "Secret", "type": "kubernetes.io/dockerconfigjson",
			"data": map[string]any{".dockerconfigjson": encode("{}")},
		}}
		pull.SetName("registry")
		pull.SetNamespace("default")
		pull.SetAnnotations(map[string]string{prefix + "dockerconfigjson": "registry"})
		if _, err := target.Create(ctx, pull, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		for _, value := range []string{`{"auths":{"registry.example":{"auth":"YTpz"}}}`, `{"auths":{"registry.example":{"auth":"Yjpy"}}}`} {
			write("registry", value, key)
			verify(base.Pending, "second")
			verify(base.Converged, "second")
			live, err := target.Get(ctx, "registry", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			data, _, _ := unstructured.NestedStringMap(live.Object, "data")
			if len(data) != 1 || data[".dockerconfigjson"] != encode(value) {
				t.Fatal("wrong pull Secret data")
			}
		}
	})})
	if result, err := runner.Run(ctx, &host); err != nil || result.State != base.Converged {
		t.Fatalf("%+v %v", result, err)
	}
}
