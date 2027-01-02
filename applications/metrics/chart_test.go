package metrics

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

func render(t *testing.T, flags ...string) string {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("Helm is unavailable")
	}
	args := []string{"template", "metrics", "chart", "--namespace", "chomage-system", "--set", "storageClassName=local-ssd"}
	out, err := exec.Command("helm", append(args, flags...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return string(out)
}

func TestPodDiscovery(t *testing.T) {
	manifest := render(t)
	for _, want := range []string{
		"kind: ClusterRoleBinding", "resources: [pods]", "verbs: [list, watch]",
		"role: pod", "follow_redirects: false", "kind: PersistentVolumeClaim", `storageClassName: "local-ssd"`,
		`name: "metrics-data"`, `claimName: "metrics-data"`, `storage: "5Gi"`, "accessModes: [ReadWriteOnce]",
		"quay.io/prometheus/prometheus@sha256:", "action: keepequal",
		"__meta_kubernetes_pod_annotation_prometheus_io_scrape",
		"__meta_kubernetes_pod_annotation_prometheus_io_port",
		"target_label: __meta_kubernetes_pod_container_port_number",
	} {
		if !strings.Contains(manifest, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(manifest, "target_label: __address__") {
		t.Error("must preserve the discovered Pod address")
	}
}

func TestScopedDiscoveryAndStorage(t *testing.T) {
	manifest := render(t, "--set", "namespaces={alpha,beta},existingClaim=history,retentionSize=4GB,retentionTime=7d")
	for _, want := range []string{`namespace: "alpha"`, `namespace: "beta"`, `names: ["alpha","beta"]`, `claimName: "history"`, `time: "7d"`, `size: "4GB"`} {
		if !strings.Contains(manifest, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(manifest, "kind: PersistentVolumeClaim") || strings.Count(manifest, "kind: RoleBinding") != 2 || strings.Contains(manifest, "kind: ClusterRoleBinding") || strings.Contains(manifest, "emptyDir:") {
		t.Fatal("unexpected discovery scope or storage")
	}
}

func TestCustomClaim(t *testing.T) {
	manifest := render(t, "--set", "claimName=history,storageSize=12Gi")
	for _, want := range []string{`name: "history"`, `claimName: "history"`, `storage: "12Gi"`, "helm.sh/resource-policy: keep"} {
		if !strings.Contains(manifest, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(manifest, "emptyDir:") {
		t.Error("unexpected ephemeral storage")
	}
}

func TestInvalidStorage(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("Helm is unavailable")
	}
	for _, tc := range []struct {
		flags []string
		want  string
	}{
		{nil, "storageClassName"},
		{[]string{"--set", "storageClassName=bad_name"}, "storageClassName"},
		{[]string{"--set", "storageClassName=ssd,existingClaim=a,claimName=b"}, "either existingClaim or claimName"},
	} {
		out, err := exec.Command("helm", append([]string{"template", "metrics", "chart"}, tc.flags...)...).CombinedOutput()
		if err == nil || !strings.Contains(string(out), tc.want) {
			t.Errorf("expected error mentioning %s, got %s", tc.want, out)
		}
	}
}

func TestGrafanaProvisioning(t *testing.T) {
	var dashboard struct {
		UID    string
		Tags   []string
		Panels []struct {
			Datasource struct{ UID string }
			Targets    []struct{ Expr string }
		}
	}
	var source struct {
		Prune       bool
		Datasources []struct{ UID, Type, URL string }
	}
	for _, doc := range strings.Split(render(t), "\n---\n") {
		if !strings.Contains(doc, "grafana.chomage.dev/") {
			continue
		}
		var cm struct {
			Metadata struct {
				Namespace string
				Labels    map[string]string
			}
			Data map[string]string
		}
		if err := yaml.Unmarshal([]byte(doc), &cm); err != nil || cm.Metadata.Namespace != "chomage-metrics" {
			t.Fatalf("invalid Grafana ConfigMap: %v", err)
		}
		if cm.Metadata.Labels["grafana.chomage.dev/dashboard"] == "true" {
			if err := json.Unmarshal([]byte(cm.Data["metrics.json"]), &dashboard); err != nil {
				t.Fatal(err)
			}
		}
		if cm.Metadata.Labels["grafana.chomage.dev/datasource"] == "true" {
			if err := yaml.Unmarshal([]byte(cm.Data["prometheus.yaml"]), &source); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !source.Prune || len(source.Datasources) != 1 {
		t.Fatal("missing prunable Prometheus data source")
	}
	ds := source.Datasources[0]
	if ds.UID != "chomage-prometheus" || ds.Type != "prometheus" || ds.URL != "http://prometheus.chomage-metrics.svc:9090" {
		t.Fatal(ds)
	}
	if dashboard.UID != "chomage-metrics" || !slices.Contains(dashboard.Tags, "chomage") || len(dashboard.Panels) == 0 {
		t.Fatal("missing Metrics dashboard")
	}
	for _, p := range dashboard.Panels {
		if p.Datasource.UID != ds.UID || len(p.Targets) == 0 || p.Targets[0].Expr == "" {
			t.Fatal(p)
		}
	}
}
