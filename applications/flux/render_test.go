package flux

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

func config(t *testing.T) intent.Config {
	t.Helper()
	c, err := intent.Load("../../examples/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c.GitOps = &intent.GitOps{Repository: "ssh://git@git.example.org/group/instance.git", Branch: "main", SyncNamespace: "sync", WorkloadNamespace: "applications"}
	m := c.Machines["beacon"]
	m.Hostname = "node-one"
	c.Machines["beacon"] = m
	c.Services = map[string]intent.Service{"welcome": {Kind: "http", Machine: "beacon", Message: "Hello <script>&"}}
	return c
}
func TestScopeAndCredentials(t *testing.T) {
	c := config(t)
	objs := BindingResources(c, []byte("synthetic"), []byte("host"))
	if len(objs) != 8 {
		t.Fatal(len(objs))
	}
	for _, o := range objs {
		if o.Metadata.Labels[InstanceLabel] != c.Cluster.Trust.SystemUID {
			t.Fatal("missing instance owner")
		}
		b, err := json.Marshal(o)
		if err != nil {
			t.Fatal(err)
		}
		if o.Kind == "Role" && (strings.Contains(string(b), "secrets") || strings.Contains(string(b), `"*"`) || strings.Contains(string(b), "persistentvolumeclaims")) {
			t.Fatal("excess privilege")
		}
		if o.Kind == "Secret" && (!strings.Contains(string(b), `"immutable":true`) || o.Metadata.Namespace != c.GitOps.SyncNamespace) {
			t.Fatal("secret scope")
		}
		if o.Kind == "GitRepository" && (!strings.Contains(string(b), `"branch":"main"`) || !strings.Contains(string(b), `"sparseCheckout":["deploy","resources/services"]`)) {
			t.Fatal("unbounded source")
		}
		if o.Kind == "Kustomization" && (!strings.Contains(string(b), `"path":"./deploy"`) || !strings.Contains(string(b), `"serviceAccountName":"chomage-reconcile"`) || !strings.Contains(string(b), `"deletionPolicy":"Orphan"`)) {
			t.Fatal("unbounded reconciliation")
		}
	}
}
func TestRejectAmbiguousServices(t *testing.T) {
	for _, edit := range []func(*intent.Config){
		func(c *intent.Config) { c.GitOps.Branch = "HEAD" },
		func(c *intent.Config) { c.GitOps.WorkloadNamespace = "kube-system" },
		func(c *intent.Config) { c.GitOps.Repository = "https://bad:bad@example.org/a.git" },
		func(c *intent.Config) { c.Services = nil },
		func(c *intent.Config) { c.RetireServices = []string{"welcome"} },
		func(c *intent.Config) {
			s := c.Services["welcome"]
			s.Image = "nginx:latest"
			c.Services["welcome"] = s
		},
		func(c *intent.Config) { s := c.Services["welcome"]; s.Machine = "missing"; c.Services["welcome"] = s },
	} {
		c := config(t)
		edit(&c)
		if err := c.Validate(); err == nil {
			t.Fatal("accepted unsafe config")
		}
	}
}
