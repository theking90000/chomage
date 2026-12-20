package intent

import (
	"reflect"
	"strings"
	"testing"
)

func TestKubernetesAccess(t *testing.T) {
	c, f := splitFixture(t)
	const grant = `apiVersion: chomage.dev/v1
kind: KubernetesAccess
metadata: {name: alice}
spec:
  cluster: CLUSTER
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
	raw := strings.Replace(grant, "CLUSTER", c.Cluster.Name, 1)
	f["other/names.yaml"] = []byte(raw)
	got, err := f.Compile()
	if err != nil || len(got.KubernetesAccess["alice"].Rules) != 2 || len(got.ClusterAccess) != 0 {
		t.Fatal("independent access declaration", err)
	}
	split, err := Split(got)
	if err != nil {
		t.Fatal(err)
	}
	round, err := split.Compile()
	if err != nil || !reflect.DeepEqual(round.KubernetesAccess, got.KubernetesAccess) {
		t.Fatal("round trip", err)
	}
	for _, change := range [][2]string{
		{"cluster: " + c.Cluster.Name, "cluster: other"},
		{"rules:\n", "networkMember: laptop\n  rules:\n"},
		{"[development, qa]", "[]"}, {"development", "chomage-sync"}, {"development", "kube-system"},
		{"development", "qa"}, {"development", "true"}, {"development", "'*'"}, {"development", "foo/bar"},
		{"pods/log", "pods/exec"}, {"pods/log", "secrets"}, {"pods/log", "*"}, {"list", "create"},
		{"[apps]", "[apps, batch]"}, {"[apps]", "[rbac.authorization.k8s.io]"},
		{"deployments/scale", "deployments"}, {"[get, patch]", "[]"}, {"[get, patch]", "[bind]"},
		{"[get, patch]", "[get, true]"}, {"[get, patch]", "[get, patch]\n      groups: [system:masters]"},
	} {
		f["other/names.yaml"] = []byte(strings.Replace(raw, change[0], change[1], 1))
		if _, err := f.Draft(); err == nil {
			t.Errorf("accepted %v", change)
		}
	}
}
