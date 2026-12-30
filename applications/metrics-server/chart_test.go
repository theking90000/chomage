package metricsserver

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"io"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/util/yaml"
)

type object = map[string]any

func render(t *testing.T, overrides ...string) map[string]object {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("Helm is unavailable")
	}
	args := []string{"template", "metrics-server", "chart", "--namespace", "chomage-system"}
	data, err := exec.Command("helm", append(args, overrides...)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	decoder := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)
	objects := map[string]object{}
	for {
		var obj object
		if err := decoder.Decode(&obj); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		key := obj["kind"].(string) + "/" + obj["metadata"].(object)["name"].(string)
		if objects[key] != nil {
			t.Fatal("duplicate", key)
		}
		objects[key] = obj
	}
	return objects
}

func checkScraping(t *testing.T, objects map[string]object, resolution string) object {
	t.Helper()
	deployment := objects["Deployment/metrics-server"]["spec"].(object)
	if deployment["replicas"] != float64(1) {
		t.Fatal("expected one replica")
	}
	pod := deployment["template"].(object)["spec"].(object)
	container := pod["containers"].([]any)[0].(object)
	requests := container["resources"].(object)["requests"]
	if !reflect.DeepEqual(requests, object{"cpu": "100m", "memory": "200Mi"}) {
		t.Fatalf("unexpected resource requests: %v", requests)
	}
	toleration := object{"key": "node-role.kubernetes.io/control-plane", "operator": "Exists", "effect": "NoSchedule"}
	if !reflect.DeepEqual(pod["tolerations"], []any{toleration}) {
		t.Fatalf("unexpected tolerations: %v", pod["tolerations"])
	}
	args := container["args"].([]any)
	if !slices.Contains(args, any("--kubelet-port=10250")) || !slices.Contains(args, any("--metric-resolution="+resolution)) {
		t.Fatalf("unexpected scrape arguments: %v", args)
	}
	policy := objects["FirewallPolicy/metrics-server"]["spec"].(object)
	if policy["protocol"] != "tcp" || !reflect.DeepEqual(policy["ports"], []any{float64(10250)}) {
		t.Fatalf("expected only TCP 10250: %v", policy)
	}
	if !slices.Contains(args, any("--kubelet-certificate-authority=/var/run/secrets/kubernetes.io/serviceaccount/ca.crt")) || slices.Contains(args, any("--kubelet-insecure-tls")) {
		t.Fatal("expected kubelet TLS verification with the service account CA")
	}
	sources := policy["sources"].([]any)
	if !reflect.DeepEqual(pod["nodeSelector"], object{"node-role.kubernetes.io/control-plane": ""}) || !reflect.DeepEqual(pod["nodeSelector"], sources[0].(object)["nodeSelector"].(object)["matchLabels"]) || sources[1].(object)["namespace"] != "chomage-metrics-server" {
		t.Fatal("scheduling and firewall sources differ")
	}
	return container
}

func TestMetricsServer(t *testing.T) {
	data, err := os.ReadFile("chart/values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]string
	if err := yaml.Unmarshal(data, &values); err != nil {
		t.Fatal(err)
	}
	if len(values) != 2 || values["metricResolution"] != "15s" || !strings.Contains(values["image"], "@sha256:") {
		t.Fatalf("unexpected values: %v", values)
	}
	objects := render(t)
	if checkScraping(t, objects, "15s")["image"] != values["image"] {
		t.Fatal("missing upstream image")
	}
	decode := func(v any) []byte {
		data, err := base64.StdEncoding.DecodeString(v.(string))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	secret := objects["Secret/metrics-server-tls"]["data"].(object)
	pair, err := tls.X509KeyPair(decode(secret["tls.crt"]), decode(secret["tls.key"]))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	api := objects["APIService/v1beta1.metrics.k8s.io"]["spec"].(object)
	if !roots.AppendCertsFromPEM(decode(api["caBundle"])) || api["insecureSkipTLSVerify"] == true {
		t.Fatal("unverified APIService")
	}
	svc := api["service"].(object)
	dns := svc["name"].(string) + "." + svc["namespace"].(string) + ".svc"
	if _, err := pair.Leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: dns}); err != nil {
		t.Fatal(err)
	}
}

func TestMetricsOverrides(t *testing.T) {
	objects := render(t, "--set", "image=example.org/metrics-server:test,metricResolution=30s")
	if checkScraping(t, objects, "30s")["image"] != "example.org/metrics-server:test" {
		t.Fatal("image override ignored")
	}
}
