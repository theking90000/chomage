package kubestatemetrics

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

func TestStateExporter(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("Helm is unavailable")
	}
	raw, err := exec.Command(helm, "template", "kube-state-metrics", "chart").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	manifest := string(raw)
	for _, want := range []string{"kube-state-metrics@sha256:", "resources: [nodes, pods, persistentvolumeclaims]", "resources: [deployments]", "--resources=nodes,pods,persistentvolumeclaims,deployments", `prometheus.io/port: "8080"`, "path: /readyz"} {
		if !strings.Contains(manifest, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(manifest, "secrets") || strings.Count(manifest, "verbs: [list, watch]") != 2 {
		t.Fatal("unexpected RBAC")
	}
	for _, doc := range strings.Split(manifest, "\n---\n") {
		if !strings.Contains(doc, "kubernetes-resources.json:") {
			continue
		}
		var cm struct{ Data map[string]string }
		if err := yaml.Unmarshal([]byte(doc), &cm); err != nil {
			t.Fatal(err)
		}
		dashboard := cm.Data["kubernetes-resources.json"]
		if !json.Valid([]byte(dashboard)) || !strings.Contains(dashboard, "exported_namespace") || !strings.Contains(dashboard, "chomage-prometheus") {
			t.Fatal("invalid dashboard")
		}
		_, after, ok := strings.Cut(manifest, "--metric-allowlist=")
		if !ok {
			t.Fatal("missing metric filter")
		}
		allowed, _, _ := strings.Cut(after, "\n")
		for _, metric := range strings.FieldsFunc(dashboard, func(r rune) bool { return r != '_' && (r < 'a' || r > 'z') }) {
			if strings.HasPrefix(metric, "kube_") && !strings.Contains(","+allowed+",", ","+metric+",") {
				t.Errorf("metric %q absent from allowlist", metric)
			}
		}
		return
	}
	t.Fatal("missing dashboard")
}
