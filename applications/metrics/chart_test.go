package metrics

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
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
	for _, name := range []string{"metrics", "workloads", "cluster-overview", "container-sizing", "storage", "control-plane"} {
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

func TestScrapingDoesNotChooseThePrometheusNode(t *testing.T) {
	for _, manifest := range []string{render(t), render(t, "--set", "namespaces={demo},existingClaim=history")} {
		var d appsv1.Deployment
		for _, doc := range strings.Split(manifest, "\n---\n") {
			if strings.Contains(doc, "kind: Deployment\n") {
				if err := yaml.Unmarshal([]byte(doc), &d); err != nil {
					t.Fatal(err)
				}
			}
		}
		pod := d.Spec.Template.Spec
		if d.Name != "prometheus" || len(pod.NodeSelector) != 0 || pod.NodeName != "" || pod.Affinity != nil || pod.SchedulerName != "" {
			t.Fatalf("expected a freely schedulable Prometheus Deployment, got %q with node %q, labels %v, affinity %v, scheduler %q", d.Name, pod.NodeName, pod.NodeSelector, pod.Affinity, pod.SchedulerName)
		}
	}
}

func TestAuthenticatedDiscovery(t *testing.T) {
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
	if err := yaml.Unmarshal([]byte(cm.Data["prometheus.yml"]), &cfg); err != nil || len(cfg.Jobs) != 5 {
		t.Fatal("invalid scrape config", err)
	}
	paths := map[string]string{"kubelet": "/metrics", "kubelet-resource": "/metrics/resource", "cadvisor": "/metrics/cadvisor"}
	for _, job := range cfg.Jobs {
		if job["follow_redirects"] != false {
			t.Fatal("redirects enabled")
		}
		if job["job_name"] == "kubernetes-pods" {
			for _, rule := range job["relabel_configs"].([]any) {
				if rule.(map[string]any)["target_label"] == "__address__" {
					t.Fatal("must preserve the discovered Pod address")
				}
			}
			if job["authorization"] != nil {
				t.Fatal("pod scrape carries credentials")
			}
			continue
		}
		name, _ := job["job_name"].(string)
		tls, _ := job["tls_config"].(map[string]any)
		auth, _ := job["authorization"].(map[string]any)
		const sa = "/var/run/secrets/kubernetes.io/serviceaccount/"
		if name == "apiserver" {
			if tls["server_name"] != "kubernetes.default.svc" {
				t.Fatal("missing API server identity")
			}
		} else if path, known := paths[name]; !known || job["metrics_path"] != path {
			t.Fatalf("unexpected scrape job %s", name)
		}
		if job["scheme"] != "https" ||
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
