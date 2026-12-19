package delivery

import (
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func demo(t *testing.T) intent.Config {
	t.Helper()
	c, err := intent.Load("../../../tests/fixtures/offline/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c.GitOps = &intent.GitOps{Repository: "ssh://git@git.example.org/group/instance.git", Branch: "main", SyncNamespace: "sync", WorkloadNamespace: "applications"}
	m := c.Machines["beacon"]
	m.Hostname = "node-one"
	c.Machines["beacon"] = m
	c.Charts = "https://charts.example.org/chomage"
	c.Applications = map[string]intent.Application{"welcome": {Package: "http", Version: "1.0.0", Values: map[string]any{"machine": "beacon", "message": "First"}}}
	return c
}

func TestRefuseForeignObjectsAndCredentialChanges(t *testing.T) {
	c := demo(t)
	for _, o := range flux.BindingResources(c, []byte("a"), []byte("b")) {
		live := serverObject(t, o)
		if a, err := inspect(o, nil); err != nil || !a.create {
			t.Fatal(o.Kind)
		}
		if a, err := inspect(o, live); err != nil || a != nil {
			t.Fatal(o.Kind, err)
		}
		labels := child(child(live, "metadata"), "labels")
		labels[flux.InstanceLabel] = "another"
		if _, err := inspect(o, live); err == nil {
			t.Fatal("adopted foreign", o.Kind)
		}
		labels[flux.InstanceLabel] = c.Cluster.Trust.SystemUID
		switch o.Kind {
		case "Secret":
			child(live, "data")["identity"] = "another"
		case "Kustomization":
			child(live, "spec")["kubeConfig"] = map[string]any{}
		case "GitRepository":
			child(live, "spec")["ref"] = map[string]any{"commit": "untrusted"}
		case "Role":
			live["rules"] = []any{}
		case "RoleBinding":
			live["subjects"] = []any{}
		default:
			continue
		}
		if _, err := inspect(o, live); err == nil {
			t.Fatal("accepted unsafe drift of", o.Kind)
		}
	}
}

func TestOnlyCurrentFluxRevision(t *testing.T) {
	status := map[string]any{"observedGeneration": float64(2), "lastAppliedRevision": "new", "conditions": []any{map[string]any{"type": "Ready", "status": "True", "observedGeneration": float64(2)}}}
	live := map[string]any{"metadata": map[string]any{"generation": float64(2)}, "status": status}
	if !current(live, "Kustomization", "new") || current(live, "Kustomization", "old") {
		t.Fatal("revision check")
	}
	status["observedGeneration"] = float64(1)
	if current(live, "Kustomization", "new") {
		t.Fatal("stale generation")
	}
}

func TestOnlyOwnedTimingDriftIsPatchable(t *testing.T) {
	c := demo(t)
	for _, o := range flux.BindingResources(c, nil, nil) {
		if o.Kind != "Kustomization" {
			continue
		}
		live := serverObject(t, o)
		meta := child(live, "metadata")
		e := meta["managedFields"].([]any)[0].(kubernetes.Fields)
		spec := child(child(e, "fieldsV1"), "f:spec")
		delete(spec, "f:interval")
		child(live, "spec")["interval"] = "2m0s"
		if _, err := inspect(o, live); err == nil {
			t.Fatal("unowned field")
		}
		spec["f:interval"] = kubernetes.Fields{}
		a, err := inspect(o, live)
		if err != nil || a == nil || len(a.patch) != 3 || a.patch[0]["value"] != meta["uid"] || a.patch[1]["value"] != "100" || a.patch[2]["path"] != "/spec/interval" {
			t.Fatal("unsafe or missing patch", err)
		}
		e["manager"] = "foreign"
		if _, err := inspect(o, live); err == nil {
			t.Fatal("foreign field")
		}
		e["manager"] = "chomage-bootstrap"
		child(live, "spec")["targetNamespace"] = "foreign"
		if _, err := inspect(o, live); err == nil {
			t.Fatal("redirect")
		}
	}
}
