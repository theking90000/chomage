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
	out, err := exec.Command(helm, "template", "node-exporter", "chart", "--set", "scraperNodeSelector.trusted=yes").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, s := range []string{"kind: DaemonSet", "hostNetwork: true", "automountServiceAccountToken: false", "recursiveReadOnly: Enabled", "runAsNonRoot: true", "--web.listen-address=[$(HOST_IP)]:9100", `prometheus.io/node-label: "true"`, `prometheus.io/port: "9100"`, "ports: [9100]", `matchLabels: {"trusted":"yes"}`, "node-exporter@sha256:"} {
		if !strings.Contains(string(out), s) {
			t.Errorf("missing %s", s)
		}
	}
	for _, doc := range strings.Split(string(out), "\n---\n") {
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
		return
	}
	t.Fatal("missing Nodes dashboard")
}
