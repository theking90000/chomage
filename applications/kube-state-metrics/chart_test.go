package kubestatemetrics

import (
	"encoding/json"
	"os/exec"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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

	var account corev1.ServiceAccount
	var role rbacv1.ClusterRole
	var binding rbacv1.ClusterRoleBinding
	var deployment appsv1.Deployment
	var dashboard corev1.ConfigMap
	objects := map[string]any{
		"ServiceAccount": &account, "ClusterRole": &role, "ClusterRoleBinding": &binding,
		"Deployment": &deployment, "ConfigMap": &dashboard,
	}
	for _, doc := range strings.Split(string(raw), "\n---\n") {
		var meta metav1.TypeMeta
		if err := yaml.Unmarshal([]byte(doc), &meta); err != nil {
			t.Fatal(err)
		}
		if meta.Kind == "Namespace" {
			continue
		}
		obj := objects[meta.Kind]
		if obj == nil {
			t.Fatalf("unexpected or repeated %s", meta.Kind)
		}
		if err := yaml.Unmarshal([]byte(doc), obj); err != nil {
			t.Fatal(err)
		}
		delete(objects, meta.Kind)
	}
	if len(objects) != 0 {
		t.Fatalf("missing objects: %v", objects)
	}

	want := []rbacv1.PolicyRule{
		{APIGroups: []string{""}, Resources: []string{"nodes", "pods", "persistentvolumeclaims"}, Verbs: []string{"list", "watch"}},
		{APIGroups: []string{"apps"}, Resources: []string{"deployments"}, Verbs: []string{"list", "watch"}},
	}
	if !reflect.DeepEqual(role.Rules, want) {
		t.Errorf("unexpected access: %v", role.Rules)
	}
	pod := deployment.Spec.Template
	if account.Namespace != deployment.Namespace || account.Name != pod.Spec.ServiceAccountName {
		t.Error("exporter must use the dedicated service account")
	}
	subject := rbacv1.Subject{Kind: "ServiceAccount", Namespace: account.Namespace, Name: account.Name}
	if binding.RoleRef.Name != role.Name || !slices.Equal(binding.Subjects, []rbacv1.Subject{subject}) {
		t.Errorf("unexpected role binding: %v", binding)
	}
	if pod.Annotations["prometheus.io/scrape"] != "true" || pod.Annotations["prometheus.io/port"] != "8080" {
		t.Error("missing pod discovery annotations")
	}
	if len(pod.Spec.Containers) != 1 {
		t.Fatal("expected one exporter container")
	}
	container := pod.Spec.Containers[0]
	if !strings.Contains(container.Image, "kube-state-metrics@sha256:") || !slices.Contains(container.Args, "--resources=nodes,pods,persistentvolumeclaims,deployments") {
		t.Errorf("unexpected exporter: %s %v", container.Image, container.Args)
	}
	if probe := container.ReadinessProbe; probe == nil || probe.HTTPGet == nil || probe.HTTPGet.Path != "/readyz" || probe.HTTPGet.Port.String() != "telemetry" {
		t.Error("missing telemetry readiness probe")
	}

	data := dashboard.Data["kubernetes-resources.json"]
	if dashboard.Labels["grafana.chomage.dev/dashboard"] != "true" || !json.Valid([]byte(data)) || !strings.Contains(data, "exported_namespace") || !strings.Contains(data, "chomage-prometheus") {
		t.Fatal("invalid dashboard")
	}
	for _, arg := range container.Args {
		if filter, ok := strings.CutPrefix(arg, "--metric-allowlist="); ok {
			allowed := regexp.MustCompile(filter)
			for _, metric := range regexp.MustCompile(`\bkube_\w+`).FindAllString(data, -1) {
				if !allowed.MatchString(metric) || allowed.MatchString(metric+"_extra") || allowed.MatchString("other_"+metric) {
					t.Errorf("expected exact match for %q", metric)
				}
			}
			return
		}
	}
	t.Fatal("missing metric filter")
}

func TestRejectUnsupportedNamespaceFilter(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("Helm is unavailable")
	}
	out, err := exec.Command(helm, "template", "kube-state-metrics", "chart", "--set", "namespaces={private}").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "namespaces") {
		t.Fatalf("expected rejection of ineffective namespace filter, got %s", out)
	}
}
