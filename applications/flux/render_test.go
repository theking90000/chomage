package flux

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications"
	"github.com/theking90000/chomage/configuration/intent"
)

func config(t *testing.T) intent.Config {
	t.Helper()
	c, err := intent.Load("../../examples/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c.GitOps = &intent.GitOps{Repository: "ssh://git@git.example.org/group/instance.git", Branch: "generated/applications", SyncNamespace: "sync", WorkloadNamespace: "applications"}
	m := c.Machines["beacon"]
	m.Hostname = "node-one"
	c.Machines["beacon"] = m
	c.Services = map[string]intent.Service{"welcome": {Kind: "http", Machine: "beacon", Message: "Hello <script>&"}}
	return c
}
func TestDeterministicPrivateHTTP(t *testing.T) {
	c := config(t)
	a, err := applications.Render(c)
	if err != nil {
		t.Fatal(err)
	}
	b, err := applications.Render(c)
	if err != nil || !bytes.Equal(a, b) {
		t.Fatal("unstable rendering")
	}
	for _, s := range []string{"16Mi", "Recreate", "ClusterIP", "automountServiceAccountToken: false", "&lt;script&gt;", "RuntimeDefault", "kubernetes.io/hostname: node-one", "readOnlyRootFilesystem: true", "@sha256:"} {
		if !bytes.Contains(a, []byte(s)) {
			t.Error("missing", s)
		}
	}
	for _, s := range []string{"kind: Secret", "kind: Namespace", "kind: Role", "NodePort", "LoadBalancer", "hostNetwork", "<script>", "192.0.2.10", c.Cluster.Trust.SystemUID, c.GitOps.Repository} {
		if bytes.Contains(a, []byte(s)) {
			t.Error("unexpected", s)
		}
	}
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
		if o.Kind == "Kustomization" && (!strings.Contains(string(b), `"serviceAccountName":"chomage-reconcile"`) || !strings.Contains(string(b), `"deletionPolicy":"Orphan"`)) {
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
		if _, err := applications.Render(c); err == nil {
			t.Fatal("accepted unsafe config")
		}
	}
}
