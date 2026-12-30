package metricsserver

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"io"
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

func TestMetricsServer(t *testing.T) {
	objects := render(t)
	pod := objects["Deployment/metrics-server"]["spec"].(object)["template"].(object)["spec"].(object)
	container := pod["containers"].([]any)[0].(object)
	args := container["args"].([]any)
	if !strings.Contains(container["image"].(string), "@sha256:") || !slices.Contains(args, any("--kubelet-port=10250")) || !slices.Contains(args, any("--kubelet-certificate-authority=/var/run/secrets/kubernetes.io/serviceaccount/ca.crt")) {
		t.Fatal("expected pinned image and verified kubelet TLS")
	}
	policy := objects["FirewallPolicy/metrics-server"]["spec"].(object)
	sources := policy["sources"].([]any)
	if !reflect.DeepEqual(pod["nodeSelector"], object{"node-role.kubernetes.io/control-plane": ""}) || !reflect.DeepEqual(pod["nodeSelector"], sources[0].(object)["nodeSelector"].(object)["matchLabels"]) || sources[1].(object)["namespace"] != "chomage-metrics-server" {
		t.Fatal("scheduling and firewall sources differ")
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
	objects := render(t, "--set", "nodeSelector.pool=monitoring,kubelet.port=10443,kubelet.caBundle=custom")
	policy := objects["FirewallPolicy/metrics-server"]["spec"].(object)
	source := policy["sources"].([]any)[0].(object)
	if !reflect.DeepEqual(source["nodeSelector"].(object)["matchLabels"], object{"pool": "monitoring"}) || policy["ports"].([]any)[0] != float64(10443) || objects["ConfigMap/kubelet-ca"] == nil {
		t.Fatal("override did not reach firewall or CA bundle")
	}
	if render(t, "--set", "firewall.enabled=false")["FirewallPolicy/metrics-server"] != nil {
		t.Fatal("firewall opt-out ignored")
	}
}
