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
		"source_labels: [__meta_kubernetes_pod_node_name]\n            target_label: scrape_node",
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
	for _, want := range []string{`namespace: "alpha"`, `namespace: "beta"`, `names: ["alpha","beta"]`, `claimName: "history"`, `time: "7d"`, "kind: ClusterRoleBinding\nmetadata: {name: chomage-metrics-kubelet}", "role: node", `size: "4GB"`} {
		if !strings.Contains(manifest, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(manifest, "kind: PersistentVolumeClaim") || strings.Count(manifest, "kind: RoleBinding") != 2 || strings.Count(manifest, "kind: ClusterRoleBinding") != 1 || strings.Contains(manifest, "emptyDir:") {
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
	var dashboards map[string]string
	type dashboard struct {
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
			dashboards = cm.Data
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
	for _, name := range []string{"metrics", "workloads", "cluster-overview", "container-sizing"} {
		var d dashboard
		if err := json.Unmarshal([]byte(dashboards[name+".json"]), &d); err != nil {
			t.Fatal(name, err)
		}
		if d.UID != "chomage-"+name || !slices.Contains(d.Tags, "chomage") || len(d.Panels) == 0 {
			t.Fatal(name, "invalid dashboard")
		}
		for _, p := range d.Panels {
			if p.Datasource.UID != ds.UID || len(p.Targets) == 0 {
				t.Fatal(name, p)
			}
			for _, target := range p.Targets {
				if target.Expr == "" {
					t.Fatal(name, "empty query")
				}
			}
		}
	}
}

func TestKubeletDiscovery(t *testing.T) {
	manifest := render(t)
	for _, want := range []string{
		"resources: [nodes]", "resources: [nodes/metrics]", "kind: FirewallPolicy",
		"ports: [10250]", "podSelector:\n        matchLabels: {app: prometheus}",
		"nodeSelector:\n        matchLabels: {kubernetes.io/os: linux}",
	} {
		if !strings.Contains(manifest, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(manifest, "nodes/proxy") || strings.Contains(manifest, "insecure_skip_verify") {
		t.Fatal("unexpected kubelet proxy access or insecure TLS")
	}
	var cm struct{ Data map[string]string }
	for _, doc := range strings.Split(manifest, "\n---\n") {
		if strings.Contains(doc, "kind: Deployment") && strings.Contains(doc, "nodeSelector:") {
			t.Error("kubelet discovery must not constrain Prometheus placement")
		}
		if !strings.Contains(doc, "prometheus.yml: |") {
			continue
		}
		if err := yaml.Unmarshal([]byte(doc), &cm); err != nil {
			t.Fatal(err)
		}
	}
	var cfg struct {
		Jobs []map[string]any `json:"scrape_configs"`
	}
	if err := yaml.Unmarshal([]byte(cm.Data["prometheus.yml"]), &cfg); err != nil || len(cfg.Jobs) != 4 {
		t.Fatal("invalid scrape config", err)
	}
	paths := map[string]string{"kubelet": "/metrics", "kubelet-resource": "/metrics/resource", "cadvisor": "/metrics/cadvisor"}
	for _, job := range cfg.Jobs {
		if job["follow_redirects"] != false {
			t.Fatal("redirects enabled")
		}
		if job["job_name"] == "kubernetes-pods" {
			if job["authorization"] != nil {
				t.Fatal("pod scrape carries credentials")
			}
			continue
		}
		name, _ := job["job_name"].(string)
		tls, _ := job["tls_config"].(map[string]any)
		auth, _ := job["authorization"].(map[string]any)
		const sa = "/var/run/secrets/kubernetes.io/serviceaccount/"
		if job["metrics_path"] != paths[name] || job["scheme"] != "https" ||
			tls["ca_file"] != sa+"ca.crt" || auth["credentials_file"] != sa+"token" ||
			job["metric_relabel_configs"] == nil {
			t.Fatalf("invalid secure job %v", job)
		}
		delete(paths, name)
	}
	if len(paths) != 0 {
		t.Errorf("missing jobs %v", paths)
	}
}

func TestCapacityRules(t *testing.T) {
	manifest := render(t)
	for _, want := range []string{"rule_files: [/etc/prometheus/capacity.yml]", "capacity.yml: |", "chomage:active_pod", "chomage:container_requests", "chomage:container_limits"} {
		if !strings.Contains(manifest, want) {
			t.Errorf("missing %s", want)
		}
	}
}

func TestCapacityEstimates(t *testing.T) {
	tool, err := exec.LookPath("promtool")
	if err != nil {
		t.Skip("promtool is unavailable")
	}
	if out, err := exec.Command(tool, "test", "rules", "capacity_test.yml").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
