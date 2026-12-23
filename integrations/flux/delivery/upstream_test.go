package delivery

import (
	"os"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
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
