package secrets

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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
		verify := func(state base.State, want string, staleReason ...string) *unstructured.Unstructured {
			t.Helper()
			client.ClearActions()
			result, err := reconcile(ctx, client)
			if err != nil || result.State != state {
				t.Fatalf("got %+v %v", result, err)
			}
			const identity = "Secret default/consumer key identity:"
			if len(staleReason) > 0 {
				if !strings.Contains(result.Message, identity+" "+staleReason[0]+" (existing data may be stale)") {
					t.Fatalf("missing stale delivery report: %s", result.Message)
				}
			} else if strings.Contains(result.Message, identity) {
				t.Fatalf("unexpected report for recovered key: %s", result.Message)
			}
			if state != base.Pending && len(client.Actions()) != 1 {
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

		// The same Secret may be seen by agents with different identities or
		// inventories. Neither lost access nor a missing input grants removal.
		authorized := ctx
		ctx = credentials.WithIdentities(ctx)
		verify(base.Converged, "second", "needs another identity for Credential/mine")
		ctx = authorized
		if err := api.Delete(ctx, "mine", metav1.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
		verify(base.Blocked, "second", "Credential/mine is missing from the current inventory")
		write("mine", "inaccessible", other)
		verify(base.Converged, "second", "needs another identity for Credential/mine")
		write("mine", "third", key)
		live = verify(base.Pending, "third")
		verify(base.Converged, "third")

		// Dropping the request leaves its data alone and stops reporting it.
		live.SetAnnotations(nil)
		if _, err := target.Update(ctx, live, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		write("mine", "fourth", key)
		verify(base.Converged, "third")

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
		ctx = credentials.WithIdentities(ctx)
		verify(base.Unknown, "third")
		ctx = authorized
		for _, value := range []string{`{"auths":{"registry.example":{"auth":"YTpz"}}}`, `{"auths":{"registry.example":{"auth":"Yjpy"}}}`} {
			write("registry", value, key)
			verify(base.Pending, "third")
			verify(base.Converged, "third")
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

func TestUnreadableCredential(t *testing.T) {
	key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		status int
		want   string
	}{
		{http.StatusForbidden, "get Credential mine: permission denied"},
		{http.StatusServiceUnavailable, "get Credential mine: read failed"},
		{http.StatusOK, "invalid or inaccessible Credential"},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, `{"apiVersion":"credentials.chomage.dev/v1","kind":"Credential","metadata":{"name":"mine"},"spec":{"encrypted":"sensitive-source"}}`)
			}))
			defer source.Close()
			config := []byte(fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: test
  cluster: {server: %q}
contexts:
- name: test
  context: {cluster: test}
current-context: test
`, source.URL))
			ctx := credentials.WithIdentities(resources.WithKubeconfig(t.Context(), config), key)
			secret := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Secret"}}
			secret.SetName("consumer")
			secret.SetNamespace("default")
			secret.SetAnnotations(map[string]string{prefix + "token": "mine"})
			for _, filled := range []bool{false, true} {
				want := "Secret default/consumer key token: " + tc.want
				if filled {
					secret.Object["data"] = map[string]any{"token": "c2Vuc2l0aXZl"}
					want += " (existing data may be stale)"
				}
				client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{secrets: "SecretList"}, secret)
				result, err := reconcile(ctx, client)
				if err != nil || result.State != base.Blocked || result.Message != want || len(client.Actions()) != 1 {
					t.Fatalf("filled=%t: got %+v %v", filled, result, err)
				}
			}
		})
	}
}
