package grafana

import (
	"regexp"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

const discoveryValues = "storageClassName=local,credentialsRef.name=key,ingress.domain=g.example.org"

func TestDiscoveryScope(t *testing.T) {
	renderChart(t, discoveryValues+",discoveryNamespaces={ALL,apps}", "ALL must be the only")
	renderChart(t, discoveryValues+",discoveryNamespaces={Bad}", "discoveryNamespaces")
	for _, tc := range []struct {
		set, namespaces string
		bindings        int
	}{
		{"", "ALL", 0},
		{",discoveryNamespaces={chomage-grafana}", "chomage-grafana", 1},
		{",discoveryNamespaces={apps,infra}", "apps,infra", 2},
		{",discoveryNamespaces={ALL}", "ALL", 0},
		{"", "", 0},
	} {
		var flags []string
		if tc.namespaces == "" {
			flags = []string{"--set-json", "discoveryNamespaces=[]"}
		}
		s := renderChart(t, discoveryValues+tc.set, "", flags...)
		if strings.Count(s, "kind: RoleBinding\n") != tc.bindings || strings.Contains(s, "kind: ClusterRoleBinding\n") != (tc.namespaces == "ALL") {
			t.Fatalf("unexpected RBAC for %q", tc.namespaces)
		}
		if tc.namespaces == "" {
			for _, unwanted := range []string{"grafana-discovery", "GF_AUTH_JWT", "grafana-provisioning", "k8s-sidecar", "serviceAccountToken:"} {
				if strings.Contains(s, unwanted) {
					t.Fatalf("disabled discovery rendered %s", unwanted)
				}
			}
			continue
		}
		if !strings.Contains(s, "resources: [configmaps]\n    verbs: [list, watch]") || strings.Contains(s, "resources: [secrets") || strings.Count(s, `name: NAMESPACE, value: "`+tc.namespaces+`"`) != 2 {
			t.Fatalf("watch scope does not match RBAC for %q", tc.namespaces)
		}
	}
}

func TestDiscoveryContainers(t *testing.T) {
	var d appsv1.Deployment
	s := renderChart(t, discoveryValues, "")
	for _, doc := range strings.Split(s, "\n---\n") {
		if strings.Contains(doc, "kind: Deployment") {
			if err := yaml.Unmarshal([]byte(doc), &d); err != nil {
				t.Fatal(err)
			}
		}
	}
	pod := d.Spec.Template.Spec
	if pod.ServiceAccountName != "grafana-discovery" || len(pod.InitContainers) != 2 || len(pod.Containers) != 1 {
		t.Fatal("expected two native sidecars")
	}
	env := func(c corev1.Container) map[string]string {
		values := map[string]string{}
		for _, v := range c.Env {
			values[v.Name] = v.Value
		}
		return values
	}
	checkResources := func(c corev1.Container, cpu, memory string) {
		t.Helper()
		r := c.Resources
		if r.Requests.Cpu().String() != cpu || r.Requests.Memory().String() != memory || r.Limits.Memory().String() != memory {
			t.Errorf("%s: expected %s CPU request and %s memory request and limit, got %+v", c.Name, cpu, memory, r)
		}
	}
	checkResources(pod.Containers[0], "100m", "512Mi")
	main := env(pod.Containers[0])
	if main["GF_AUTH_JWT_EXPECT_CLAIMS"] != `{"aud":["grafana-reload"],"sub":"system:serviceaccount:chomage-grafana:grafana-discovery"}` || main["GF_AUTH_JWT_ROLE_ATTRIBUTE_STRICT"] != "true" || main["GF_AUTH_BASIC_ENABLED"] != "false" {
		t.Fatal("reload must require the dedicated service account and audience even in SSO-only mode")
	}
	mounts := func(c corev1.Container) map[string]corev1.VolumeMount {
		m := map[string]corev1.VolumeMount{}
		for _, v := range c.VolumeMounts {
			m[v.Name] = v
		}
		return m
	}
	grafana := mounts(pod.Containers[0])
	if !grafana["provider"].ReadOnly || grafana["dashboards"].MountPath != "/tmp/dashboards" || grafana["datasources"].MountPath != "/etc/grafana/provisioning/datasources" || grafana["reload"].Name != "" {
		t.Fatal("invalid Grafana provisioning mounts")
	}
	if !strings.Contains(s, "foldersFromFilesStructure: true") || !strings.Contains(s, "path: /tmp/dashboards") || !strings.Contains(s, "audience: grafana-reload, expirationSeconds: 600") {
		t.Fatal("missing provider or dedicated reload token")
	}
	pinned := regexp.MustCompile(`^kiwigrid/k8s-sidecar:2[.]20[.]1@sha256:[a-f0-9]{64}$`)
	for i, kind := range []string{"dashboard", "datasource"} {
		c := pod.InitContainers[i]
		checkResources(c, "10m", "128Mi")
		v := env(c)
		if !pinned.MatchString(c.Image) || c.RestartPolicy == nil || *c.RestartPolicy != "Always" || c.StartupProbe == nil || c.StartupProbe.HTTPGet == nil || c.StartupProbe.HTTPGet.Path != "/healthz" || c.StartupProbe.HTTPGet.Port.IntValue() != 8080+i {
			t.Fatalf("invalid startup for %s", kind)
		}
		if v["RESOURCE"] != "configmap" || v["LABEL"] != "grafana.chomage.dev/"+kind || v["LABEL_VALUE"] != "true" || v["UNIQUE_FILENAMES"] != "true" || v["FOLDER_ANNOTATION_RESTRICT"] != "true" {
			t.Fatalf("invalid %s discovery", kind)
		}
		m := mounts(c)
		if m[c.Name].MountPath != v["FOLDER"] || !grafana[c.Name].ReadOnly || !m["api-access"].ReadOnly || (m["reload"].Name != "") != (kind == "datasource") || len(c.EnvFrom) != 0 {
			t.Fatalf("unexpected mounts or credentials for %s", kind)
		}
		if i == 0 && (v["FOLDER_ANNOTATION"] != "grafana.chomage.dev/folder" || v["REQ_URL"] != "" || len(c.VolumeMounts) != 2) {
			t.Fatal("dashboard watcher must only write files")
		}
		if i == 1 && (len(c.Args) != 1 || !strings.Contains(c.Args[0], "/api/health") || !strings.Contains(c.Args[0], "helpers.request") || !strings.Contains(c.Args[0], "exec python -u -m sidecar")) {
			t.Fatal("missing deferred reload after Grafana startup")
		}
		if i == 1 && (v["REQ_SKIP_INIT"] != "true" || v["REQ_METHOD"] != "POST" || v["REQ_TOKEN_HEADER"] != main["GF_AUTH_JWT_HEADER_NAME"] || v["REQ_TOKEN_FILE"] != "/var/run/grafana/token" || v["REQ_URL"] != "http://127.0.0.1:3000/api/admin/provisioning/datasources/reload") {
			t.Fatal("invalid datasource reload")
		}
	}
}
