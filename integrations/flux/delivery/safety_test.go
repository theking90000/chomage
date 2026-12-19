package delivery

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/theking90000/chomage/applications/flux"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func demo(t *testing.T) intent.Config {
	t.Helper()
	c, err := intent.Load("../../../examples/chomage.yaml")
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

func TestApprovalIdentityExpiryLock(t *testing.T) {
	c := demo(t)
	d := t.TempDir()
	if err := os.Chmod(d, 0700); err != nil {
		t.Fatal(err)
	}
	hosts := []byte("git.example.org ssh-ed25519 synthetic\n")
	g := Grant{
		SystemUID: c.Cluster.Trust.SystemUID, Expires: time.Now().Add(time.Hour), Repository: c.GitOps.Repository, Branch: c.GitOps.Branch,
		SyncNamespace: c.GitOps.SyncNamespace, WorkloadNamespace: c.GitOps.WorkloadNamespace, HostKeysSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(hosts)),
		MachineUUID: c.Machines["beacon"].Identity.UUID, Charts: c.Charts,
	}
	if g.check(c, g.Expires) == nil {
		t.Fatal("expired grant accepted")
	}
	b, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	for f, data := range map[string][]byte{"delivery.json": b, "known_hosts": hosts, "git-reader": []byte("-----BEGIN OPENSSH PRIVATE KEY-----\nfixture")} {
		if err := os.WriteFile(filepath.Join(d, f), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	a, err := loadApproval(c, d)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if _, err := loadApproval(c, d); err == nil {
		t.Fatal("concurrent delivery")
	}
	if err = a.valid(c); err != nil {
		t.Fatal(err)
	}
	c.GitOps.Branch = "elsewhere"
	if a.valid(c) == nil {
		t.Fatal("changed branch accepted")
	}
	c.GitOps.Branch = g.Branch
	if err = os.WriteFile(filepath.Join(d, "delivery.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if a.valid(c) == nil {
		t.Fatal("revocation ignored")
	}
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

func TestRecoveredProfileCannotWrite(t *testing.T) {
	c := demo(t)
	d := t.TempDir()
	if err := os.Chmod(d, 0700); err != nil {
		t.Fatal(err)
	}
	for f, b := range map[string]string{"git-reader": "-----BEGIN OPENSSH PRIVATE KEY-----\nfixture", "known_hosts": "git.example.org ssh-ed25519 synthetic\n"} {
		if err := os.WriteFile(filepath.Join(d, f), []byte(b), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a, err := loadApproval(c, d)
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if !a.readOnly || a.valid(c) == nil {
		t.Fatal("recovered access must not confer write authority")
	}
	if err := (client{config: c, approval: a}).apply(t.Context(), action{}); err == nil {
		t.Fatal("write accepted")
	}
}

func TestAddNetworkFieldsToOwnedSchema(t *testing.T) {
	missing := map[string]string{"clusters.chomage.dev": "network", "networkmembers.chomage.dev": "routes"}
	for _, o := range flux.BindingResources(demo(t), nil, nil) {
		name, ok := missing[o.Metadata.Name]
		if !ok {
			continue
		}
		live := serverObject(t, o)
		props := child(crdSpec(live), "properties")
		delete(props, name)
		a, err := inspect(o, live)
		if err != nil || a == nil || len(a.patch) != 3 || a.patch[2]["op"] != "add" || a.patch[2]["path"] != "/spec/versions/0/schema/openAPIV3Schema/properties/spec/properties/"+name {
			t.Fatal("missing conditional schema addition", err)
		}
		props[name] = a.patch[2]["value"]
		if a, err = inspect(o, live); err != nil || a != nil {
			t.Fatal("repeated schema edit", err)
		}
		props[name] = obj{"type": "boolean"}
		if _, err = inspect(o, live); err == nil {
			t.Fatal("replaced incompatible field")
		}
		delete(missing, o.Metadata.Name)
	}
	if len(missing) > 0 {
		t.Fatal("missing CRDs")
	}
}
