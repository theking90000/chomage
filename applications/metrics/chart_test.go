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
		"__meta_kubernetes_pod_annotation_prometheus_io_node_label", "target_label: scrape_node",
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

func TestClusterMetrics(t *testing.T) {
	plain := render(t)
	for _, unexpected := range []string{"nodes/metrics", "role: node", "kind: FirewallPolicy", "workloads.json:", "nodeSelector:"} {
		if strings.Contains(plain, unexpected) {
			t.Errorf("unexpected default %s", unexpected)
		}
	}
	scoped := render(t, "--set", "clusterMetrics=true,namespaces={alpha},scraperNodeSelector.scraper=yes")
	for _, want := range []string{"resources: [nodes/metrics]", "ports: [10250]", "metrics_path: /metrics/cadvisor", "metrics_path: /metrics/resource", "workloads.json:", "namespace: \"alpha\""} {
		if !strings.Contains(scoped, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(scoped, "nodes/proxy") || strings.Contains(scoped, "insecure_skip_verify") || strings.Count(scoped, `{"scraper":"yes"}`) != 2 {
		t.Fatal("unexpected access or placement")
	}
	var cm struct{ Data map[string]string }
	for _, doc := range strings.Split(scoped, "\n---\n") {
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
	if err := yaml.Unmarshal([]byte(cm.Data["prometheus.yml"]), &cfg); err != nil || len(cfg.Jobs) < 4 {
		t.Fatal("invalid scrape config", err)
	}
	for _, job := range cfg.Jobs {
		if job["follow_redirects"] != false {
			t.Fatal("redirects enabled")
		}
		if job["job_name"] == "kubernetes-pods" {
			if job["authorization"] != nil {
				t.Fatal("pod scrape carries credentials")
			}
		} else if job["scheme"] != "https" || job["tls_config"] == nil || job["authorization"] == nil || job["metric_relabel_configs"] == nil {
			t.Fatalf("invalid secure job %v", job)
		}
	}
}

func TestCapacityDashboards(t *testing.T) {
	manifest := render(t, "--set", "clusterMetrics=true")
	for _, want := range []string{"rule_files: [/etc/prometheus/capacity.yml]", "capacity.yml: |", "chomage:active_pod", "chomage:container_requests", "chomage:container_limits"} {
		if !strings.Contains(manifest, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, doc := range strings.Split(manifest, "\n---\n") {
		if !strings.Contains(doc, "cluster-overview.json:") {
			continue
		}
		var cm struct{ Data map[string]string }
		if err := yaml.Unmarshal([]byte(doc), &cm); err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, name := range []string{"metrics", "workloads", "cluster-overview", "container-sizing", "storage", "control-plane"} {
			var d struct {
				UID    string
				Tags   []string
				Panels []struct {
					Datasource struct{ UID string }
					Targets    []struct{ Expr string }
				}
			}
			if err := json.Unmarshal([]byte(cm.Data[name+".json"]), &d); err != nil {
				t.Fatal(name, err)
			}
			if d.UID == "" || seen[d.UID] || !slices.Contains(d.Tags, "chomage") || len(d.Panels) == 0 {
				t.Fatal(name, "missing or duplicate dashboard")
			}
			seen[d.UID] = true
			for _, p := range d.Panels {
				if p.Datasource.UID != "chomage-prometheus" || len(p.Targets) == 0 || p.Targets[0].Expr == "" {
					t.Fatal(name, "invalid panel")
				}
			}
		}
		return
	}
	t.Fatal("missing capacity dashboards")
}

func TestCapacityRules(t *testing.T) {
	tool, err := exec.LookPath("promtool")
	if err != nil {
		t.Skip("promtool is unavailable")
	}
	if out, err := exec.Command(tool, "test", "rules", "capacity_test.yml").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestControlPlaneEndpoints(t *testing.T) {
	const endpoints = `controlPlaneEndpoints={"scheduler":{"targets":["scheduler.example.org:10259"],"secretName":"scheduler-metrics"},"etcd":{"targets":["[fd00::1]:2381"],"secretName":"etcd-metrics"},"controllerManager":{"targets":["controller.example.org:10257"],"secretName":"controller-metrics"}}`
	m := render(t, "--set-json", endpoints)
	for _, want := range []string{`nonResourceURLs: ["/metrics"]`, "server_name: kubernetes.default.svc", "job_name: apiserver", "[fd00::1]:2381"} {
		if !strings.Contains(m, want) {
			t.Errorf("missing %s", want)
		}
	}
	for name, secret := range map[string]string{"scheduler": "scheduler-metrics", "controllerManager": "controller-metrics", "etcd": "etcd-metrics"} {
		_, rest, found := strings.Cut(m, "job_name: "+name+"\n")
		job, _, _ := strings.Cut(rest, "- job_name:")
		if !found || strings.Contains(job, "authorization:") {
			t.Fatalf("missing or token-bearing %s job", name)
		}
		dir := "/etc/metrics-tls/" + name
		for _, want := range []string{"scheme: https", "follow_redirects: false", "ca_file: " + dir + "/ca.crt", "cert_file: " + dir + "/tls.crt", "key_file: " + dir + "/tls.key"} {
			if !strings.Contains(job, want) {
				t.Errorf("%s missing %s", name, want)
			}
		}
		if !strings.Contains(m, "mountPath: "+dir+", readOnly: true") || !strings.Contains(m, `secretName: "`+secret+`"`) {
			t.Errorf("missing %s credentials", name)
		}
	}
	if strings.Contains(m, "insecure_skip_verify") || strings.Contains(m, "resources: [secrets]") {
		t.Fatal("unexpected credential use")
	}
	for _, targets := range []string{
		strings.Replace(endpoints, "10259", "65536", 1),
		strings.Replace(endpoints, "scheduler.example.org", "http://scheduler.example.org", 1),
		strings.Replace(endpoints, "scheduler-metrics", "", 1),
		strings.Replace(endpoints, "controllerManager", "unknown", 1),
	} {
		if err := exec.Command("helm", "template", "metrics", "chart", "--set", "storageClassName=test", "--set-json", targets).Run(); err == nil {
			t.Errorf("accepted invalid endpoints %v", targets)
		}
	}
}
