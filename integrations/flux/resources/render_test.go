package resources

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
	"go.yaml.in/yaml/v3"
)

func config(t *testing.T) intent.Config {
	t.Helper()
	c, e := intent.Load("../../../tests/fixtures/offline/chomage.yaml")
	if e != nil {
		t.Fatal(e)
	}
	c.GitOps = &intent.GitOps{Repository: "ssh://git@git.example.org/group/instance.git", Branch: "main", SyncNamespace: "sync", WorkloadNamespace: "applications"}
	return c
}

func TestScopeAndCredentials(t *testing.T) {
	for _, repo := range []string{"", "oci://registry.example.org/team", "https://charts.example.org/chomage"} {
		c := config(t)
		c.Charts = repo
		objs := BindingResources(c, []byte("synthetic"), []byte("host"))
		want := 8
		if repo != "" {
			want += 4
		}
		if len(objs) != want {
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
			raw := string(b)
			if o.Kind == "Role" {
				if strings.Contains(raw, `"*"`) || strings.Contains(raw, "persistentvolumeclaims") || o.Metadata.Namespace != c.GitOps.WorkloadNamespace {
					t.Fatal("excess privilege")
				}
				if o.Metadata.Name == Reconciler && (strings.Contains(raw, "secrets") || strings.Contains(raw, "deployments") || strings.Contains(raw, "helmreleases") || strings.Contains(raw, "configmaps") || !strings.Contains(raw, "chomage.dev")) {
					t.Fatal("reconciler privilege")
				}
			}
			if o.Kind == "Secret" && (!strings.Contains(raw, `"immutable":true`) || o.Metadata.Namespace != c.GitOps.SyncNamespace) {
				t.Fatal("secret scope")
			}
			if o.Kind == "GitRepository" && (!strings.Contains(raw, `"branch":"main"`) || !strings.Contains(raw, "!*.yaml") || strings.Contains(raw, "sparseCheckout")) {
				t.Fatal("unexpected source")
			}
			if o.Kind == "Kustomization" {
				spec := o.Fields["spec"].(kubernetes.Fields)
				names, ok := ProtectedApplications(spec["patches"])
				if !ok || len(names) != 0 || spec["path"] != "./" || spec["serviceAccountName"] != Reconciler || spec["deletionPolicy"] != "Orphan" {
					t.Fatal("unsafe reconciliation")
				}
			}
			if o.Kind == "HelmRepository" && (!strings.Contains(raw, repo) || o.Metadata.Namespace != "applications") {
				t.Fatal("wrong chart source")
			}
		}
	}
}

func TestProtectedApplications(t *testing.T) {
	c := config(t)
	c.Permissions = map[string]intent.Permission{
		"one":   {Application: "zulu"},
		"two":   {Application: "alpha"},
		"three": {Application: "alpha"},
	}
	objects := BindingResources(c, nil, nil)
	patches := objects[len(objects)-1].Fields["spec"].(kubernetes.Fields)["patches"].([]any)
	if names, ok := ProtectedApplications(patches); !ok || !slices.Equal(names, []string{"alpha", "zulu"}) {
		t.Fatalf("unexpected exclusions: %v", names)
	}
	for _, bad := range [][]any{patches[1:], {patches[0], patches[2], patches[1]}, {patches[0], patches[1], patches[1]}, {patches[0], fluxSpec(exclude("Application", ".*"))}} {
		if _, ok := ProtectedApplications(bad); ok {
			t.Fatal("accepted foreign exclusion")
		}
	}
	patches[1].(kubernetes.Fields)["patch"] = "arbitrary"
	if _, ok := ProtectedApplications(patches); ok {
		t.Fatal("accepted foreign patch")
	}
	if slices.Contains(instanceResources(), "permissions") || slices.Contains(CRDNames(), "permissions.chomage.dev") {
		t.Fatal("bootstrap-only permissions reached Kubernetes")
	}
}

func TestDirectResources(t *testing.T) {
	if _, err := exec.LookPath("flux"); err != nil {
		t.Skip("flux CLI unavailable")
	}
	c := config(t)
	c.Charts = "oci://registry.example.org/team"
	c.Permissions = map[string]intent.Permission{"console-access": {Application: "console"}}
	objs := BindingResources(c, nil, nil)
	rendered, err := yaml.Marshal(objs[len(objs)-1])
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	binding := filepath.Join(root, "binding.yaml")
	if err = os.WriteFile(binding, rendered, 0600); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(root, "repo")
	dir := filepath.Join(src, "my files")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	base, err := os.ReadFile("../../../tests/fixtures/offline/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	stream := string(base) + `---
apiVersion: chomage.dev/v1
kind: Permission
metadata: {name: console-access}
spec: {application: console}
---
apiVersion: chomage.dev/v1
kind: Permission
metadata: {name: another-access}
spec: {application: console}
---
apiVersion: chomage.dev/v1
kind: Application
metadata: {name: console}
spec: {package: {registry: packages, name: console}, version: 3.2.1}
---
apiVersion: chomage.dev/v1
kind: Key
metadata: {name: workshop}
spec: {type: ssh, encrypted: ciphertext}
---
apiVersion: chomage.dev/v1
kind: Application
metadata: {name: reader}
spec: {package: {registry: packages, name: news}, version: 3.2.1, values: {message: "Hello from Git"}}
`
	p := filepath.Join(dir, "é #2, group.yaml")
	run := func() (string, error) {
		cmd := exec.CommandContext(t.Context(), "flux", "build", "kustomization", Binding, "--namespace", "sync", "--dry-run", "--in-memory-build", "--kustomization-file", binding, "--path", src)
		cmd.Env = []string{"HOME=" + root, "PATH=" + os.Getenv("PATH"), "LC_ALL=C"}
		out, e := cmd.CombinedOutput()
		return string(out), e
	}
	if err = os.WriteFile(p, []byte(stream), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := run()
	if err != nil {
		t.Fatal(err, out)
	}
	dec := yaml.NewDecoder(bytes.NewBufferString(strings.TrimSuffix(out, "---\n")))
	got := map[string]bool{}
	for {
		var o kubernetes.Object
		err := dec.Decode(&o)
		if err == io.EOF {
			break
		}
		if err != nil || o.APIVersion != intent.LocalAPIVersion || o.Metadata.Namespace != "applications" {
			t.Fatalf("unexpected resource %v %v", o, err)
		}
		got[o.Kind+"/"+o.Metadata.Name] = true
	}
	if len(got) != 4 || !got["Cluster/workshop"] || !got["Key/workshop"] || !got["Machine/beacon"] || !got["Application/reader"] || !strings.Contains(out, "ciphertext") || !strings.Contains(out, "Hello from Git") {
		t.Fatal(out)
	}
}
