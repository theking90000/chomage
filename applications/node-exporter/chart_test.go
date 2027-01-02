package nodeexporter

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

func TestNodeExporter(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("Helm is unavailable")
	}
	out, err := exec.Command(helm, "template", "node-exporter", "chart").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	manifest := string(out)
	for _, s := range []string{
		"kind: DaemonSet", "hostNetwork: true", "automountServiceAccountToken: false",
		"recursiveReadOnly: Enabled", "runAsNonRoot: true", "node-exporter@sha256:",
		"--web.listen-address=[$(HOST_IP)]:9100", `prometheus.io/scrape: "true"`, `prometheus.io/port: "9100"`,
		"kind: FirewallPolicy", "ports: [9100]",
		`- namespace: chomage-metrics
      podSelector:
        matchLabels: {app: prometheus}`,
		`- nodeSelector:
        matchLabels: {kubernetes.io/os: linux}`,
	} {
		if !strings.Contains(manifest, s) {
			t.Errorf("missing %s", s)
		}
	}
	for _, doc := range strings.Split(manifest, "\n---\n") {
		if !strings.Contains(doc, "nodes.json:") {
			continue
		}
		var cm struct{ Data map[string]string }
		if err := yaml.Unmarshal([]byte(doc), &cm); err != nil {
			t.Fatal(err)
		}
		data := cm.Data["nodes.json"]
		if !json.Valid([]byte(data)) || !strings.Contains(data, "scrape_node") || !strings.Contains(data, "chomage-prometheus") {
			t.Fatal("invalid Nodes dashboard")
		}
		// Reserved blocks are free even when ordinary users cannot allocate them.
		if !strings.Contains(data, "1 - node_filesystem_free_bytes") || strings.Contains(data, "1 - node_filesystem_avail_bytes") {
			t.Fatal("filesystem usage must exclude free reserved blocks")
		}
		return
	}
	t.Fatal("missing Nodes dashboard")
}
