package main

import (
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/distribution"
)

func TestSnapshotUsesOnlyVisibleCoreVersions(t *testing.T) {
	cluster := distribution.NewResource("Cluster", "workshop", fields{"repository": sampleRepo, "talos": "v1.14.8"})
	machine := distribution.NewResource("Machine", "beacon", fields{"provisioning": fields{"address": "192.0.2.1"}})
	foreign := cluster
	foreign.APIVersion, foreign.Spec = "example.org/v1", fields{"talos": "foreign"}
	stale := machine
	stale.APIVersion, stale.Spec = coreapi.Group+"/v99", fields{}
	view := readSnapshot([]resource{cluster, machine, foreign, stale}).view("revision", "")
	if view.Instance != "workshop" || view.Cluster["talos"] != "v1.14.8" || view.GitOps.Repository != sampleRepo || view.GitOps.Branch != "main" {
		t.Fatal("cluster declaration lost or replaced by another API group")
	}
	if len(view.Machines) != 1 || view.Machines[0].Address != "192.0.2.1" || view.Machines[0].Source != "Machine/beacon.yaml" {
		t.Fatal("machine declaration lost or replaced by an unsupported API version")
	}
}

func TestApplicationPublicValues(t *testing.T) {
	for _, data := range []string{
		"kind: Secret", "token: hidden", "apiVersion: example/v1", "unknown: value",
		"replicas: 2\n---\nkind: Secret", "replicas: 1\nreplicas: 2", "replicas: &a 1",
		"replicas: !!int 1", "replicas: 1\n# password: hidden", "replicas: 1\n# -----BEGIN PRIVATE KEY-----",
		"image: registry.invalid/team/app:latest", "image: {repository: registry.invalid/app, tag: v1.2.3}",
		"resources: {limits: {memory: 1Mi}, requests: {memory: 2Mi}}",
		"resources: {requests: {cpu: unlimited}}", "image: {pullSecrets: [{name: bad}]}",
		"serviceAccount: admin", "securityContext: {privileged: true}", "resources.requests.cpu: 10m",
	} {
		body := "apiVersion: chomage.dev/v1\nkind: Application\nmetadata: {name: x}\nspec:\n  package: {registry: packages, name: http}\n  version: 1.0.0\n  values:\n    " + strings.ReplaceAll(data, "\n", "\n    ") + "\n"
		if _, ok := publicDocuments([]byte(body)); ok {
			t.Errorf("unsafe public values accepted: %s", data)
		}
	}
}

func TestPlacementAndIdentity(t *testing.T) {
	s := readSnapshot(sample())
	original := string(s.files["Application/welcome.yaml"])
	draft := strings.ReplaceAll(original, "welcome", "new")
	draft = strings.Replace(draft, "spec:", "spec:\n  namespace: monitoring", 1)
	op, _, err := s.prepare(editRequest{Path: "Application/new.yaml", Content: draft})
	if err != nil || op.Op != "create" || op.Spec["namespace"] != "monitoring" {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(draft, "monitoring", coreapi.IsolatedNamespace, 1), strings.Replace(draft, "1.0.0", "2.0.0", 1), draft + "---\n" + draft} {
		if _, _, err = s.prepare(editRequest{Path: "Application/new.yaml", Content: bad}); err == nil {
			t.Fatal("accepted protected edit")
		}
	}
	if _, _, err = s.prepare(editRequest{Path: "Application/welcome.yaml", Content: strings.ReplaceAll(draft, "new", "welcome")}); err == nil {
		t.Fatal("moved existing release")
	}
}
