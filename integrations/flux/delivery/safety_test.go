package delivery

import (
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func demo(t *testing.T) instance.Config {
	t.Helper()
	c, err := instance.Load("../../../tests/fixtures/offline/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c.GitOps = &coreapi.GitOps{Repository: "ssh://git@git.example.org/group/instance.git", Branch: "main"}
	m := c.Machines["beacon"]
	m.Hostname = "node-one"
	c.Machines["beacon"] = m
	c.Applications = map[string]coreapi.Application{}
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

func TestExternalAnnotationCannotMaskProtectedDrift(t *testing.T) {
	_, f := fixture(t, "complete", true)
	o := f.expected[gitRepo]
	for name, edit := range map[string]func(obj){
		"owner":      func(m obj) { child(child(m, "metadata"), "labels")[flux.OwnerLabel] = "other" },
		"instance":   func(m obj) { child(child(m, "metadata"), "labels")[flux.InstanceLabel] = "other" },
		"selector":   func(m obj) { child(child(m, "metadata"), "labels")["reconcile.fluxcd.io/watch"] = "Enabled" },
		"ownership":  func(m obj) { child(m, "metadata")["managedFields"] = nil },
		"source":     func(m obj) { child(m, "spec")["url"] = "https://other.invalid" },
		"credential": func(m obj) { child(child(m, "spec"), "secretRef")["name"] = "other" },
		"trigger":    func(m obj) { child(child(m, "metadata"), "annotations")["reconcile.fluxcd.io/requestedAt"] = "now" },
		"helm":       func(m obj) { child(child(m, "metadata"), "annotations")["meta.helm.sh/release-name"] = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			live := serverObject(t, o)
			child(live, "metadata")["annotations"] = obj{"inventory.example.com/team": "platform"}
			child(live, "spec")["interval"] = "2m0s"
			edit(live)
			if change, err := inspect(o, live); err == nil || change != nil {
				t.Fatal("unsafe drift allowed alongside timing repair")
			}
		})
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
