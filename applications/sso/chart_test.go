package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/util/yaml"
)

const chartValues = "image=controller:test,admin.username=operator,admin.email=ops@example.com,ingress.domain=sso.example.com,credentialsRef.name=sealed-key,"

func TestSSOChart(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is not installed")
	}
	render := func(extra string) ([]byte, error) {
		return exec.Command(helm, "template", "sso", "chart", "-n", "chomage-system", "--set", chartValues+extra).CombinedOutput()
	}
	for _, invalid := range []string{"storageClassName=local,admin.username=", "storageClassName=local,admin.email=", "pvcName=data", "storageClassName=local,credentialsRef.name=", "storageClassName=local,ingress.domain="} {
		if output, err := render(invalid); err == nil || !strings.Contains(string(output), "set ") {
			t.Fatalf("invalid values %s: %v %s", invalid, err, output)
		}
	}
	for _, name := range []string{"", "custom-data"} {
		out, err := render("storageClassName=local,pvcName=" + name)
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		if name == "" {
			name = "pocket-id-data"
		}
		d := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(out), 4096)
		counts := map[string]int{}
		for {
			var obj object
			if err := d.Decode(&obj); err == io.EOF {
				break
			} else if err != nil {
				t.Fatal(err)
			}
			counts[obj.GetKind()]++
			s := spec(&obj)
			switch obj.GetKind() {
			case "PersistentVolumeClaim":
				if obj.GetName() != name || s["storageClassName"] != "local" || obj.GetAnnotations()["helm.sh/resource-policy"] != "keep" {
					t.Fatal(obj)
				}
			case "Secret":
				if obj.GetAnnotations()["credentials.chomage.dev/key"] != "sealed-key" || obj.Object["data"] != nil || obj.Object["stringData"] != nil {
					t.Fatal(obj)
				}
			case "PocketIDInstance":
				ref := s["encryptionKey"].(fields)["valueFrom"].(fields)["secretKeyRef"].(fields)
				_, hasRoute := s["route"]
				if s["appUrl"] != "https://sso.example.com" || s["persistence"].(fields)["existingClaim"] != name || ref["key"] != "key" || ref["name"] != "pocket-id-encryption" || hasRoute {
					t.Fatal(s)
				}
			case "PocketIDClaimMappingPolicy":
				if obj.GetName() != denyName || s["inheritBuiltIn"] != false || len(list(s, "claimMappings")) != 0 {
					t.Fatal(obj)
				}
			case "Job":
				pod := s["template"].(fields)["spec"].(fields)
				container := list(pod, "containers")[0].(fields)
				if obj.GetAnnotations()["helm.sh/hook"] != "pre-delete" || pod["serviceAccountName"] != "sso-cleanup" || list(container, "args")[0] != "pre-delete" || container["image"] != "controller:test" {
					t.Fatal(obj)
				}
			case "PocketIDUser":
				if obj.GetName() != adminName || s["admin"] != true || s["loginCodeOnCreate"] != true || s["username"].(fields)["value"] != "operator" || s["email"].(fields)["value"] != "ops@example.com" {
					t.Fatal(s)
				}
			}
		}
		for kind, n := range map[string]int{"CustomResourceDefinition": 3, "Deployment": 2, "Secret": 1, "PocketIDInstance": 1, "PocketIDUser": 1, "HTTPRoute": 0, "PocketIDClaimMappingPolicy": 1, "Job": 1, "PersistentVolumeClaim": 1} {
			if counts[kind] != n {
				t.Fatalf("%s: got %d, expected %d", kind, counts[kind], n)
			}
		}
	}
}

// Exercise Helm's actual upgrade lookup without consulting the developer's cluster.
func TestDatabaseUpgrade(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is not installed")
	}
	mux := http.NewServeMux()
	for path, body := range map[string]string{
		"/apis/pocketid.internal/v1alpha1": `{"groupVersion":"pocketid.internal/v1alpha1","resources":[{"name":"pocketidinstances","kind":"PocketIDInstance","namespaced":true}]}`,
		"/api/v1":                          `{"groupVersion":"v1","resources":[{"name":"persistentvolumeclaims","kind":"PersistentVolumeClaim","namespaced":true}]}`,
		"/apis/pocketid.internal/v1alpha1/namespaces/system/pocketidinstances/pocket-id": `{"kind":"PocketIDInstance","spec":{"persistence":{"existingClaim":"original"}}}`,
		"/apis/pocketid.internal/v1alpha1/namespaces/lost/pocketidinstances/pocket-id":   `{"kind":"PocketIDInstance","spec":{"persistence":{"existingClaim":"original"}}}`,
		"/api/v1/namespaces/system/persistentvolumeclaims/original":                      `{"kind":"PersistentVolumeClaim"}`,
	} {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, body)
		})
	}
	server := httptest.NewServer(mux)
	defer server.Close()
	for _, tc := range []struct{ ns, pvc, want string }{
		{"system", "original", ""},
		{"system", "other", "pvcName cannot change"},
		{"system", "", "pvcName cannot change"},
		{"lost", "original", "missing SQLite claim"},
		{"unknown", "original", "cannot verify the installed PocketIDInstance"},
	} {
		output, err := exec.Command(helm, "template", "sso", "chart", "--dry-run=server", "--is-upgrade", "--kube-apiserver", server.URL, "--kubeconfig", os.DevNull, "-n", tc.ns, "--set", chartValues+"storageClassName=local,pvcName="+tc.pvc).CombinedOutput()
		if (err == nil) != (tc.want == "") || !strings.Contains(string(output), tc.want) {
			t.Fatalf("upgrade %+v: %v %.400s", tc, err, output)
		}
	}
}
