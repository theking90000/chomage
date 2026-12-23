package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/integrations/flux/release"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func httpDefinition(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../../applications/http/chart/crds/httpmessages.yaml")
	must(t, err)
	return string(raw)
}

func TestUpstreamDefinition(t *testing.T) {
	k, _ := fixture(t, "complete", true)
	pin := exampleApplication()
	pin.Namespace = coreapi.IsolatedNamespace
	pin.Digest = testPlatform().Digest
	k.config.Applications["example"] = pin
	parse := func(data string) (kubernetes.Object, error) {
		return upstreamObject(k.config, "example", "59e927e5-2450-46c9-8682-07af5d6e0fd8", []byte(data))
	}
	raw := httpDefinition(t)
	protected := strings.ReplaceAll(raw, "http.example.org", "http.k8s.io")
	approved := strings.Replace(protected, "metadata:", "metadata:\n  annotations:\n    api-approved.kubernetes.io: https://example.org/review/1", 1)
	_, err := parse(strings.Replace(approved, "required: [spec]", "", 1))
	must(t, err)
	for _, bad := range []string{
		protected, strings.Replace(approved, "https:", "http:", 1),
		strings.ReplaceAll(approved, "http.k8s.io", "rbac.authorization.k8s.io"),
		strings.ReplaceAll(raw, "http.example.org", "http.chomage.dev"),
		strings.ReplaceAll(raw, "http.example.org", "chomage.dev"),
		strings.ReplaceAll(raw, "http.example.org", "helm.toolkit.fluxcd.io"),
		strings.Replace(raw, "metadata:", "metadata:\n  labels: {owner: me}", 1),
		strings.Replace(raw, "  group:", "  conversion: {strategy: Webhook}\n  group:", 1),
		strings.Replace(raw, "Namespaced", "Cluster", 1),
		raw + "---\nkind: ClusterRole\n",
	} {
		if _, err := parse(bad); err == nil {
			t.Errorf("accepted unsafe upstream definition")
		}
	}
	old, err := parse(raw)
	must(t, err)
	live := serverObject(t, old)
	if diff, err := inspect(old, live); err != nil || diff != nil {
		t.Fatal("defaulted CRD did not converge", err)
	}
	pin.Digest = "sha256:" + strings.Repeat("b", 64)
	k.config.Applications["example"] = pin
	for _, unsafe := range []string{
		strings.Replace(raw, "v1alpha1", "v1beta1", 1),
		strings.Replace(raw, "maxLength: 200", "maxLength: 10", 1),
		strings.Replace(raw, "enabled:", "renamed:", 1),
		strings.Replace(raw, "enabled:", "extra: {type: string, default: x}\n                enabled:", 1),
	} {
		next, err := parse(unsafe)
		must(t, err)
		if _, err := inspect(next, live); err == nil {
			t.Fatal("unsafe change accepted")
		}
	}
	next, err := parse(strings.Replace(raw, "enabled:", "extra: {type: string}\n                enabled:", 1))
	must(t, err)
	if diff, err := inspect(next, live); err != nil || diff == nil || len(diff.patch) != 5 {
		t.Fatal("optional property not approved for review", err)
	}
	child(child(live, "metadata"), "labels")[coreapi.ApplicationUIDLabel] = k.config.Cluster.Trust.SystemUID
	if _, err := inspect(next, live); err == nil {
		t.Fatal("adopted a previous installation's definition")
	}
}

func TestUpstreamLifecycle(t *testing.T) {
	k, f, g := runtimeFixture(t)
	raw := httpDefinition(t)
	k.charts[g.name] = map[string]string{release.UpstreamCRDs: `["upstream/http.yaml"]`}
	k.upstream = map[string][][]byte{}
	install := func(data string) string {
		k.upstream[g.name] = [][]byte{[]byte(data)}
		o, err := upstreamObject(k.config, g.name, g.uid, []byte(data))
		must(t, err)
		f.expected[key(o)] = o
		return key(o)
	}
	id := install(raw)
	var served, interrupted bool
	request := k.request
	k.request = func(ctx context.Context, method, path string, b []byte) ([]byte, error) {
		switch path {
		case "/apis/http.example.org":
			if !served {
				return nil, apierrors.NewNotFound(schema.GroupResource{}, "http.example.org")
			}
			return []byte(`{"apiVersion":"v1","kind":"APIGroup","name":"http.example.org","versions":[{"version":"v1alpha1","groupVersion":"http.example.org/v1alpha1"}]}`), nil
		case "/apis/http.example.org/v1alpha1":
			return []byte(`{"apiVersion":"v1","kind":"APIResourceList","groupVersion":"http.example.org/v1alpha1","resources":[{"name":"httpmessages","kind":"HTTPMessage","namespaced":true}]}`), nil
		}
		response, err := request(ctx, method, path, b)
		if method == "PATCH" && interrupted {
			var patch []obj
			must(t, json.Unmarshal(b, &patch))
			if len(patch) != 5 || patch[4]["path"] != "/spec/versions/0/schema/openAPIV3Schema" {
				t.Fatal("unexpected upgrade patch")
			}
			return nil, errRequest
		}
		return response, err
	}
	reconcile := func(plan bool) Result {
		t.Helper()
		var out Result
		must(t, k.reconcileUpstream(t.Context(), plan, &out))
		return out
	}
	proposed := reconcile(true).Proposed
	if len(proposed) != 1 || !strings.Contains(proposed[0], g.digest) || !strings.Contains(proposed[0], g.uid) {
		t.Fatal("missing source or UID")
	}
	if err := k.reconcileUpstream(t.Context(), false, &Result{}); err == nil || len(f.writes) != 0 {
		t.Fatal("chart self-approved")
	}
	app := f.live["Application/chomage-apps/example"]
	k.approve = func(_ context.Context, _ string) error {
		child(app, "metadata")["uid"] = k.config.Cluster.Trust.SystemUID
		return nil
	}
	if err := k.reconcileUpstream(t.Context(), false, &Result{}); !errors.Is(err, errConcurrent) || len(f.writes) != 0 {
		t.Fatal("did not recheck Application after approval", err)
	}
	child(app, "metadata")["uid"] = g.uid
	approvals := 0
	k.approve = func(_ context.Context, question string) error {
		approvals++
		if !strings.Contains(question, "openAPIV3Schema") || !strings.Contains(question, "registry.example.org/product/example@") {
			t.Fatal("incomplete review")
		}
		return nil
	}
	k.upstream[g.name] = append(k.upstream[g.name], []byte(raw))
	if err := k.reconcileUpstream(t.Context(), false, &Result{}); err == nil || approvals != 0 {
		t.Fatal("accepted competing API claims")
	}
	k.upstream[g.name] = k.upstream[g.name][:1]
	served = true
	if err := k.reconcileUpstream(t.Context(), false, &Result{}); err == nil || approvals != 0 {
		t.Fatal("adopted existing API group")
	}
	served = false
	if out := reconcile(false); out.Pending == "" || len(f.writes) != 1 || approvals != 1 {
		t.Fatal("created without waiting for establishment", f.writes)
	}
	served = true
	if out := reconcile(false); out.Pending == "" || len(f.writes) != 1 {
		t.Fatal("discovery alone proved establishment")
	}
	establish := func() {
		live := f.live[id]
		live["status"] = obj{"storedVersions": []any{"v1alpha1"}, "acceptedNames": child(child(live, "spec"), "names"), "conditions": []any{obj{"type": "NamesAccepted", "status": "True"}, obj{"type": "Established", "status": "True"}}}
	}
	establish()
	if out := reconcile(false); out.Pending != "" || len(out.Proposed) != 0 || len(f.writes) != 1 {
		t.Fatal("established CRD did not converge")
	}
	pin := k.config.Applications[g.name]
	pin.Digest = "sha256:" + strings.Repeat("b", 64)
	k.config.Applications[g.name] = pin
	must(t, k.bindScope())
	child(app, "spec")["digest"] = pin.Digest
	install(strings.Replace(raw, "enabled:", "extra: {type: string}\n                enabled:", 1))
	child(f.live[id], "status")["storedVersions"] = []any{"v1alpha1", "v1"}
	if err := k.reconcileUpstream(t.Context(), false, &Result{}); err == nil || len(f.writes) != 1 {
		t.Fatal("ignored stored version")
	}
	establish()
	interrupted = true
	if err := k.reconcileUpstream(t.Context(), false, &Result{}); !errors.Is(err, errRequest) || len(f.writes) != 2 {
		t.Fatal("lost upgrade acknowledgement", err)
	}
	establish()
	if out := reconcile(false); out.Pending != "" || len(out.Proposed) != 0 || len(f.writes) != 2 || approvals != 2 {
		t.Fatal("replayed committed upgrade")
	}
	delete(k.config.Applications, g.name)
	must(t, k.bindScope())
	if out := reconcile(false); len(out.Proposed) != 0 || len(f.writes) != 2 || f.live[id] == nil {
		t.Fatal("removed retained definition")
	}
	k.config.Applications[g.name] = pin
	must(t, k.bindScope())
	child(app, "metadata")["uid"] = k.config.Cluster.Trust.SystemUID
	if err := k.reconcileUpstream(t.Context(), false, &Result{}); err == nil || len(f.writes) != 2 {
		t.Fatal("recreated owner inherited retained definition")
	}
}
