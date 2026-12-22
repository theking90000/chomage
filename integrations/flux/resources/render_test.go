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

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/integrations/kubernetes"

	"go.yaml.in/yaml/v3"
)

func config(t *testing.T) instance.Config {
	t.Helper()
	c, e := instance.Load("../../../tests/fixtures/offline/chomage.yaml")
	if e != nil {
		t.Fatal(e)
	}
	c.GitOps = &coreapi.GitOps{Repository: "ssh://git@git.example.org/group/instance.git", Branch: "main"}
	return c
}

func TestScopeAndCredentials(t *testing.T) {
	for _, repo := range []string{"", "registry.example.org/team"} {
		c := config(t)
		if repo != "" {
			c.Registries = map[string]coreapi.Registry{"packages": {Repository: repo}}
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
				if strings.Contains(raw, `"*"`) || strings.Contains(raw, "persistentvolumeclaims") || o.Metadata.Namespace != coreapi.DefaultWorkloads {
					t.Fatal("excess privilege")
				}
				if o.Metadata.Name == Reconciler && (strings.Contains(raw, "applications") || strings.Contains(raw, "secrets") || strings.Contains(raw, "deployments") || strings.Contains(raw, "helmreleases") || strings.Contains(raw, "configmaps") || !strings.Contains(raw, "chomage.dev")) {
					t.Fatal("reconciler privilege")
				}
			}
			if o.Kind == "Secret" && (!strings.Contains(raw, `"immutable":true`) || o.Metadata.Namespace != coreapi.DefaultSync) {
				t.Fatal("secret scope")
			}
			if o.Kind == "GitRepository" && (!strings.Contains(raw, `"branch":"main"`) || !strings.Contains(raw, "!*.yaml") || strings.Contains(raw, "sparseCheckout")) {
				t.Fatal("unexpected source")
			}
			if o.Kind == "Kustomization" {
				spec := o.Fields["spec"].(kubernetes.Fields)
				if spec["patches"] == nil || spec["path"] != "./" || spec["serviceAccountName"] != Reconciler || spec["deletionPolicy"] != "Orphan" {
					t.Fatal("unsafe reconciliation")
				}
			}
			if o.Kind == "ConfigMap" && (!strings.Contains(raw, repo) || o.Metadata.Namespace != coreapi.DefaultWorkloads) {
				t.Fatal("wrong registry approval")
			}
		}
	}
}

func TestInstanceGroupScope(t *testing.T) {
	c := config(t)
	c.Applications = map[string]coreapi.Application{"example": {}}
	want := map[string]bool{}
	for _, kind := range distribution.Catalog().Kinds() {
		want[kind.Resource+"."+kind.Group] = true
	}
	for _, rule := range instanceRole(c).Fields["rules"].([]kubernetes.Fields) {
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

func platformConfig(t *testing.T) instance.Config {
	t.Helper()
	c := config(t)
	c.Registries = map[string]coreapi.Registry{"packages": {Repository: distribution.DefaultRegistry}}
	c.Applications = map[string]coreapi.Application{coreapi.PlatformName: {
		Package: coreapi.Package{Registry: "packages", Name: "releases/chomage"},
		Version: "1.2.3", Digest: "sha256:" + strings.Repeat("a", 64),
	}}
	return c
}

func TestDistributionGrants(t *testing.T) {
	objects := BindingResources(platformConfig(t), nil, nil)
	seen := map[string]bool{}
	namespaces := append(PlatformNamespaces(), coreapi.DefaultWorkloads, coreapi.DefaultSync)
	for _, o := range objects {
		seen[o.Metadata.Name] = true
		if o.Metadata.Namespace != "" && !slices.Contains(namespaces, o.Metadata.Namespace) {
			t.Fatal("object outside selected namespaces", o.Kind, o.Metadata.Name)
		}
	}
	for owner, names := range map[string][]string{
		"core":       {Operator, AccessController, OperatorInstaller, SelfUpdate},
		"networking": {NetworkController},
		"editor":     {PermissionRules, PermissionController, Editor, EditorInstaller, EditorTLS},
		"updater":    {Updater, UpdaterInstaller},
	} {
		for _, name := range names {
			if seen[name] != distribution.Includes(owner) {
				t.Fatalf("unexpected bootstrap selection for %s (%s)", name, owner)
			}
		}
	}
}

func TestDirectResources(t *testing.T) {
	if _, err := exec.LookPath("flux"); err != nil {
		t.Skip("flux CLI unavailable")
	}
	c := platformConfig(t)
	bindings := map[string]kubernetes.Object{}
	for _, o := range BindingResources(c, nil, nil) {
		if o.Kind == "Kustomization" {
			bindings[o.Metadata.Name] = o
		}
	}
	extensions, ok := bindings[ExtensionBinding]
	if !ok {
		t.Fatal("missing external declarations sync")
	}
	spec := extensions.Fields["spec"].(kubernetes.Fields)
	if spec["serviceAccountName"] != ExtensionReconciler || spec["sourceRef"].(map[string]any)["name"] != Binding ||
		spec["dependsOn"].([]any)[0].(map[string]any)["name"] != Binding || spec["prune"] != true {
		t.Fatal("unexpected external declarations sync", spec)
	}
	root := t.TempDir()
	binding := filepath.Join(root, "binding.yaml")
	src := filepath.Join(root, "repo")
	dir := filepath.Join(src, "my files")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	base, err := os.ReadFile("../../../tests/fixtures/offline/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	stream := string(base) + `---
apiVersion: networking.chomage.dev/v1
kind: Network
metadata: {name: backbone}
spec: {subnet: 10.68.0.0/24}
`
	if distribution.Includes("editor") {
		stream += `---
apiVersion: editor.chomage.dev/v1
kind: Permission
metadata: {name: console-access}
spec:
  application: reader
  rules:
    - apiGroups: [chomage.dev]
      resources: [applications]
      verbs: [list]
`
	}
	stream += `---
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
	run := func(name string) string {
		t.Helper()
		rendered, err := yaml.Marshal(bindings[name])
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(binding, rendered, 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "flux", "build", "kustomization", name, "--namespace", coreapi.DefaultSync, "--dry-run", "--in-memory-build", "--kustomization-file", binding, "--path", src)
		cmd.Env = []string{"HOME=" + root, "PATH=" + os.Getenv("PATH"), "LC_ALL=C"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return string(out)
	}
	if err = os.WriteFile(p, []byte(stream), 0600); err != nil {
		t.Fatal(err)
	}
	if out := run(ExtensionBinding); strings.TrimSpace(out) != "" {
		t.Fatal("expected an empty extension inventory", out)
	}
	message, err := os.ReadFile("../../../applications/http/examples/hello.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// A label committed directly to Git must not route a third-party
	// declaration through the account that applies Applications.
	message = bytes.Replace(message, []byte("metadata:\n"), []byte("metadata:\n  labels: {chomage.dev/distribution: 'true'}\n"), 1)
	if err = os.WriteFile(p, append([]byte(stream+"---\n"), message...), 0600); err != nil {
		t.Fatal(err)
	}
	ext := run(ExtensionBinding)
	var o kubernetes.Object
	if err := yaml.Unmarshal([]byte(ext), &o); err != nil || strings.Count(ext, "apiVersion:") != 1 ||
		o.APIVersion != "http.example.org/v1alpha1" || o.Kind != "HTTPMessage" || o.Metadata.Name != "hello" ||
		o.Metadata.Namespace != coreapi.DefaultWorkloads || !strings.Contains(ext, "Bonjour !") {
		t.Fatal(err, ext)
	}
	out := run(Binding)
	if strings.Contains(out, "chomage.dev/distribution") {
		t.Fatal("temporary marker leaked", out)
	}
	dec := yaml.NewDecoder(bytes.NewBufferString(strings.TrimSuffix(out, "---\n")))
	got := map[string]bool{}
	for {
		var o kubernetes.Object
		err := dec.Decode(&o)
		if err == io.EOF {
			break
		}
		if err != nil || o.APIVersion != distribution.APIVersion(o.Kind) || o.Metadata.Namespace != coreapi.DefaultWorkloads {
			t.Fatalf("unexpected resource %v %v", o, err)
		}
		got[o.Kind+"/"+o.Metadata.Name] = true
	}
	if got["Permission/console-access"] != distribution.Includes("editor") {
		t.Fatal(out)
	}
	delete(got, "Permission/console-access")
	if len(got) != 5 || !got["Network/backbone"] || !got["Cluster/workshop"] || !got["Key/workshop"] || !got["Machine/beacon"] || !got["Application/reader"] || !strings.Contains(out, "ciphertext") || !strings.Contains(out, "Hello from Git") {
		t.Fatal(out)
	}
}
