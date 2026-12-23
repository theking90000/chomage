package instance

import (
	"reflect"
	"strings"
	"testing"
)

func TestKubernetesAccess(t *testing.T) {
	_, f := splitFixture(t)
	const raw = `apiVersion: chomage.dev/v1
kind: KubernetesAccess
metadata: {name: alice}
spec:
  rules:
    - namespaces: [development, qa]
      apiGroups: [""]
      resources: [pods, pods/log, services]
      verbs: [get, list, watch]
    - namespaces: [qa]
      apiGroups: [apps]
      resources: [deployments/scale]
      verbs: [get, patch]
`
	f["other/names.yaml"] = []byte(raw)
	got, err := Compile(f)
	if err != nil || len(got.KubernetesAccess["alice"].Rules) != 2 || len(got.ClusterAccess) != 0 {
		t.Fatal("independent access declaration", err)
	}
	split, err := Split(got)
	if err != nil {
		t.Fatal(err)
	}
	round, err := Compile(split)
	if err != nil || !reflect.DeepEqual(round.KubernetesAccess, got.KubernetesAccess) {
		t.Fatal("round trip", err)
	}
	const observer = "chomage-key-0123456789abcdef0123456789abcdef"
	f["other/names.yaml"] = []byte(strings.NewReplacer("development", observer, "pods, pods/log, services", "pods").Replace(raw))
	if _, err := Draft(f); err != nil {
		t.Fatal("Pod observer rejected", err)
	}
	prefix, _, _ := strings.Cut(raw, "  rules:")
	for _, role := range []string{"view", "cluster-admin"} {
		f["other/names.yaml"] = []byte(prefix + "  clusterRole: " + role + "\n")
		wide, err := Compile(f)
		if err != nil || wide.KubernetesAccess["alice"].ClusterRole != role {
			t.Fatal("cluster role", role, err)
		}
	}
	for _, invalid := range []string{"", "clusterRole: edit", "clusterRole: '*'", "clusterRole: cluster-admin\n  rules: []"} {
		f["other/names.yaml"] = []byte(prefix + "  " + invalid + "\n")
		if _, err := Draft(f); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	for _, change := range [][2]string{
		{"rules:\n", "clusterRole: view\n  rules:\n"},
		{"rules:\n", "networkMember: laptop\n  rules:\n"},
		{"[development, qa]", "[]"}, {"development", "chomage-sync"}, {"development", "chomage-updater"}, {"development", "kube-system"},
		{"development", observer}, {"development", "qa"}, {"development", "true"}, {"development", "'*'"}, {"development", "foo/bar"},
		{"pods/log", "pods/exec"}, {"pods/log", "secrets"}, {"pods/log", "*"}, {"list", "create"},
		{"[apps]", "[apps, batch]"}, {"[apps]", "[rbac.authorization.k8s.io]"},
		{"deployments/scale", "deployments"}, {"[get, patch]", "[]"}, {"[get, patch]", "[bind]"},
		{"[get, patch]", "[get, true]"}, {"[get, patch]", "[get, patch]\n      groups: [system:masters]"},
	} {
		f["other/names.yaml"] = []byte(strings.Replace(raw, change[0], change[1], 1))
		if _, err := Draft(f); err == nil {
			t.Errorf("accepted %v", change)
		}
	}
}
