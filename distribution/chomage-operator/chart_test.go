package main

import (
	"os/exec"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	"sigs.k8s.io/yaml"
)

func TestOperatorRequests(t *testing.T) {
	helm, err := exec.LookPath("helm")
	if err != nil {
		t.Skip("Helm is unavailable")
	}
	for _, tc := range []struct{ values, cpu, memory string }{
		{"image=operator:test", "50m", "96Mi"},
		{"image=operator:test,resources.requests.cpu=150m,resources.requests.memory=192Mi", "150m", "192Mi"},
	} {
		out, err := exec.Command(helm, "template", "chomage-operator", "chart", "--set", tc.values).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		var deployment appsv1.Deployment
		for _, doc := range strings.Split(string(out), "\n---\n") {
			if strings.Contains(doc, "kind: Deployment\n") {
				if err := yaml.Unmarshal([]byte(doc), &deployment); err != nil {
					t.Fatal(err)
				}
			}
		}
		containers := deployment.Spec.Template.Spec.Containers
		if len(containers) != 1 {
			t.Fatal("expected one operator container")
		}
		requests := containers[0].Resources.Requests
		if requests.Cpu().String() != tc.cpu || requests.Memory().String() != tc.memory {
			t.Errorf("%s: unexpected requests %v", tc.values, requests)
		}
	}
}
