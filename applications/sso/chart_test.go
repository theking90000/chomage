package main

import (
	"bytes"
	"io"
	"os/exec"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/util/yaml"
)

func TestSSOChart(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("helm is not installed")
	}
	render := func(extra string) ([]byte, error) {
		return exec.Command(helm, "template", "sso", "chart", "-n", "chomage-system", "--set", "image=controller:test,admin.username=operator,admin.email=ops@example.com,ingress.domain=sso.example.com,credentialsRef.name=sealed-key,"+extra).CombinedOutput()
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
				route := s["route"].(fields)
				if s["appUrl"] != "https://sso.example.com" || s["persistence"].(fields)["existingClaim"] != name || ref["key"] != "key" || ref["name"] != "pocket-id-encryption" || route["enabled"] != false {
					t.Fatal(s)
				}
			case "PocketIDUser":
				if obj.GetName() != adminName || s["admin"] != true || s["loginCodeOnCreate"] != true || s["username"].(fields)["value"] != "operator" || s["email"].(fields)["value"] != "ops@example.com" {
					t.Fatal(s)
				}
			}
		}
		for kind, n := range map[string]int{"CustomResourceDefinition": 3, "Deployment": 2, "Secret": 1, "PocketIDInstance": 1, "PocketIDUser": 1, "HTTPRoute": 0, "PersistentVolumeClaim": 1} {
			if counts[kind] != n {
				t.Fatalf("%s: got %d, expected %d", kind, counts[kind], n)
			}
		}
	}
}
