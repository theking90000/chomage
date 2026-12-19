package flux

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
	"go.yaml.in/yaml/v3"
)

func config(t *testing.T) intent.Config {
	t.Helper()
	c, e := intent.Load("../../examples/chomage.yaml")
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
				if o.Metadata.Name == Reconciler && (strings.Contains(raw, "secrets") || strings.Contains(raw, "deployments") || strings.Contains(raw, "helmreleases") != (repo != "")) {
					t.Fatal("reconciler privilege")
				}
			}
			if o.Kind == "Secret" && (!strings.Contains(raw, `"immutable":true`) || o.Metadata.Namespace != c.GitOps.SyncNamespace) {
				t.Fatal("secret scope")
			}
			if o.Kind == "GitRepository" && (!strings.Contains(raw, `"branch":"main"`) || !strings.Contains(raw, "!*.yaml") || strings.Contains(raw, "sparseCheckout")) {
				t.Fatal("unexpected source")
			}
			if o.Kind == "Kustomization" && (!strings.Contains(raw, `"path":"./"`) || !strings.Contains(raw, `"serviceAccountName":"chomage-reconcile"`) || !strings.Contains(raw, `"deletionPolicy":"Orphan"`)) {
				t.Fatal("unsafe reconciliation")
			}
			if o.Kind == "HelmRepository" && (!strings.Contains(raw, repo) || o.Metadata.Namespace != "applications") {
				t.Fatal("wrong chart source")
			}
		}
	}
}

// Exercise the installed Flux binary in offline mode. It creates its own
// in-memory Kustomization from the instance and applies the same patches as
// the controller. No cluster credentials or external chart fetch are involved.
func TestNativeTranslation(t *testing.T) {
	if _, err := exec.LookPath("flux"); err != nil {
		t.Skip("flux CLI unavailable")
	}
	c := config(t)
	c.Charts = "oci://registry.example.org/team"
	objs := BindingResources(c, nil, nil)
	rendered, err := kubernetes.YAML(objs[len(objs)-1:])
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
	base, err := os.ReadFile("../../examples/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	stream := string(base) + `---
apiVersion: chomage.dev/v1
kind: Key
metadata: {name: workshop}
spec: {encrypted: PRIVATE-MARKER}
---
apiVersion: chomage.dev/v1
kind: Network
metadata: {name: backbone}
spec: {subnet: PRIVATE-MARKER}
---
apiVersion: chomage.dev/v1
kind: NetworkMember
metadata: {name: member}
spec: {endpoint: PRIVATE-MARKER}
---
apiVersion: chomage.dev/v1
kind: ClusterMember
metadata: {name: node}
spec: {machine: PRIVATE-MARKER}
---
apiVersion: chomage.dev/v1
kind: RetiredMachine
metadata: {name: former}
spec: {uuid: PRIVATE-MARKER}
---
apiVersion: chomage.dev/v1
kind: Application
metadata: {name: reader}
spec:
  package: news
  version: 3.2.1
  serviceAccountName: untrusted
  kubeConfig: {secretRef: {name: forbidden}}
  values: {message: "Hello from Git"}
---
apiVersion: chomage.dev/v1
kind: Application
metadata: {name: empty}
spec: {package: dashboard, version: 1.0.0}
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
	for _, forbidden := range []string{"PRIVATE-MARKER", "untrusted", "forbidden", "kubeConfig", "192.0.2.10", "systemUID", "Key", "role: controlplane"} {
		if strings.Contains(out, forbidden) {
			t.Fatal("unexpected output", forbidden)
		}
	}
	dec := yaml.NewDecoder(bytes.NewBufferString(strings.TrimSuffix(out, "---\n")))
	got := map[string]bool{}
	for {
		var o kubernetes.Object
		e := dec.Decode(&o)
		if e == io.EOF {
			break
		}
		if e != nil || o.Metadata.Namespace != "applications" {
			t.Fatal(e, out)
		}
		got[o.Kind+"/"+o.Metadata.Name] = true
		if o.Kind == "HelmRelease" {
			spec := o.Fields["spec"].(map[string]any)
			chart := spec["chart"].(map[string]any)["spec"].(map[string]any)
			if spec["serviceAccountName"] != "chomage-release" || spec["releaseName"] != o.Metadata.Name || chart["sourceRef"].(map[string]any)["name"] != Binding {
				t.Fatal("unexpected release", out)
			}
			if o.Metadata.Name == "reader" && (chart["chart"] != "news" || chart["version"] != "3.2.1" || spec["values"].(map[string]any)["message"] != "Hello from Git") {
				t.Fatal("lost values", out)
			}
		}
	}
	if len(got) != 3 || !got["ConfigMap/chomage-platform"] || !got["HelmRelease/reader"] || !got["HelmRelease/empty"] {
		t.Fatal("unexpected output", out)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatal("generated files in the instance")
	}
	// Exercise the exact same YAML through intent and Flux. Quoted identities
	// must survive translation and booleans inside chart values must stay typed.
	c.Applications = map[string]intent.Application{"true": {
		Package: "off", Version: "1.0.0",
		Values: map[string]any{"flags": []any{true, false, "on", "no"}, "ratio": 0.1, "id": "9007199254740993"},
	}}
	files, err := intent.Split(c)
	if err != nil {
		t.Fatal(err)
	}
	var docs [][]byte
	for _, path := range files.Names() {
		docs = append(docs, files[path])
	}
	mixed := bytes.Join(docs, []byte("---\n"))
	checked, err := (intent.Files{"mixed.yaml": mixed}).Compile()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(p, mixed, 0600); err != nil {
		t.Fatal(err)
	}
	out, err = run()
	if err != nil {
		t.Fatal(err, out)
	}
	dec = yaml.NewDecoder(strings.NewReader(strings.TrimSuffix(out, "---\n")))
	var releases int
	for {
		var o kubernetes.Object
		if err = dec.Decode(&o); err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if o.Kind != "HelmRelease" {
			continue
		}
		releases++
		spec := o.Fields["spec"].(map[string]any)
		chart := spec["chart"].(map[string]any)["spec"].(map[string]any)
		want := checked.Applications["true"]
		if o.Metadata.Name != "true" || spec["releaseName"] != "true" || chart["chart"] != want.Package ||
			chart["version"] != want.Version || !reflect.DeepEqual(spec["values"], want.Values) {
			t.Fatal("application scalar types changed during Flux translation")
		}
	}
	if releases != 1 {
		t.Fatal("expected precisely one translated application")
	}
	for _, native := range []string{
		"apiVersion: helm.toolkit.fluxcd.io/v2\nkind: HelmRelease\nmetadata: {name: bypass}\nspec: {}\n",
		"apiVersion: v1\nkind: ConfigMap\nmetadata: {name: unrelated}\ndata: {note: synthetic}\n",
	} {
		if err = os.WriteFile(p, []byte(string(base)+"---\n"+native), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = run(); err == nil {
			t.Fatal("accepted a direct native resource")
		}
	}
}
