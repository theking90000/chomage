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
	c.GitOps = &intent.GitOps{Repository: "ssh://git@git.example.org/group/instance.git", Branch: "main"}
	return c
}

func TestScopeAndCredentials(t *testing.T) {
	for _, repo := range []string{"", "registry.example.org/team"} {
		c := config(t)
		if repo != "" {
			c.Registries = map[string]intent.Registry{"packages": {Repository: repo}}
		}
		objs := BindingResources(c, []byte("synthetic"), []byte("host"))
		want := 8
		if repo != "" {
			want++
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
				if strings.Contains(raw, `"*"`) || strings.Contains(raw, "persistentvolumeclaims") || o.Metadata.Namespace != intent.DefaultWorkloads {
					t.Fatal("excess privilege")
				}
				if o.Metadata.Name == Reconciler && (strings.Contains(raw, "applications") || strings.Contains(raw, "secrets") || strings.Contains(raw, "deployments") || strings.Contains(raw, "helmreleases") || strings.Contains(raw, "configmaps") || !strings.Contains(raw, "chomage.dev")) {
					t.Fatal("reconciler privilege")
				}
			}
			if o.Kind == "Secret" && (!strings.Contains(raw, `"immutable":true`) || o.Metadata.Namespace != intent.DefaultSync) {
				t.Fatal("secret scope")
			}
			if o.Kind == "GitRepository" && (!strings.Contains(raw, `"branch":"main"`) || !strings.Contains(raw, "!*.yaml") || strings.Contains(raw, "sparseCheckout")) {
				t.Fatal("unexpected source")
			}
			if o.Kind == "Kustomization" {
				spec := o.Fields["spec"].(kubernetes.Fields)
				if spec["patches"] != nil || spec["path"] != "./" || spec["serviceAccountName"] != Reconciler || spec["deletionPolicy"] != "Orphan" {
					t.Fatal("unsafe reconciliation")
				}
			}
			if o.Kind == "ConfigMap" && (!strings.Contains(raw, repo) || o.Metadata.Namespace != intent.DefaultWorkloads) {
				t.Fatal("wrong registry approval")
			}
		}
	}
}

func TestInstanceGroupScope(t *testing.T) {
	c := config(t)
	c.Applications = map[string]intent.Application{"example": {}}
	want := map[string]bool{}
	for _, kind := range intent.ResourceKinds() {
		want[kind.Resource+"."+kind.Group] = true
	}
	for _, rule := range instanceRole(c, nil).Fields["rules"].([]kubernetes.Fields) {
		groups := rule["apiGroups"].([]string)
		if len(groups) != 1 {
			t.Fatal("cross-group grant", rule)
		}
		for _, resource := range rule["resources"].([]string) {
			name := resource + "." + groups[0]
			if !want[name] || !slices.Contains(CRDNames(), name) {
				t.Fatal("unexpected or repeated API grant", name)
			}
			delete(want, name)
		}
	}
	if len(want) != 0 {
		t.Fatal("missing instance grants", want)
	}
}

func TestDirectResources(t *testing.T) {
	if _, err := exec.LookPath("flux"); err != nil {
		t.Skip("flux CLI unavailable")
	}
	c := config(t)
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
apiVersion: editor.chomage.dev/v1
kind: Permission
metadata: {name: console-access}
spec:
  application: reader
  rules:
    - apiGroups: [chomage.dev]
      resources: [applications]
      verbs: [list]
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
		cmd := exec.CommandContext(t.Context(), "flux", "build", "kustomization", Binding, "--namespace", intent.DefaultSync, "--dry-run", "--in-memory-build", "--kustomization-file", binding, "--path", src)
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
		if err != nil || o.APIVersion != intent.APIVersion(o.Kind) || o.Metadata.Namespace != intent.DefaultWorkloads {
			t.Fatalf("unexpected resource %v %v", o, err)
		}
		got[o.Kind+"/"+o.Metadata.Name] = true
	}
	if len(got) != 5 || !got["Permission/console-access"] || !got["Cluster/workshop"] || !got["Key/workshop"] || !got["Machine/beacon"] || !got["Application/reader"] || !strings.Contains(out, "ciphertext") || !strings.Contains(out, "Hello from Git") {
		t.Fatal(out)
	}
}
