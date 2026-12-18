package flux

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
	"go.yaml.in/yaml/v3"
)

func repoFixture(t *testing.T, access string) (intent.Config, []byte, []byte, []kubernetes.Object) {
	t.Helper()
	c := config(t)
	c.Charts = "oci://registry.example.invalid/charts"
	c.Applications = map[string]intent.Application{"ordinary": {Package: "http", Version: "1.0.0", Values: map[string]any{"message": "ordinary-payload"}}}
	f, err := intent.Split(c)
	if err != nil {
		t.Fatal(err)
	}
	var base []byte
	for _, p := range f.Names() {
		base = append(base, f[p]...)
		base = append(base, "---\n"...)
	}
	b, err := os.ReadFile("../dashboard/examples/console.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var writer []byte
	if access == "write" {
		writer = []byte("fixture-writer")
		b = bytes.Replace(b, []byte("access: read"), []byte("access: write"), 1)
	}
	f["review.yaml"] = b
	c, err = f.Compile()
	if err != nil {
		t.Fatal(err)
	}
	resources, err := RepositoryResources(c, []byte("fixture-reader"), writer, []byte("fixture-host"))
	if err != nil {
		t.Fatal(err)
	}
	base = append(base, "apiVersion: chomage.dev/v1\nkind: Keyring\nmetadata: {name: workshop}\nspec: {encrypted: PRIVATE-MARKER}\n---\n"...)
	base = append(base, "apiVersion: chomage.dev/v1\nkind: Tunnel\nmetadata: {name: backbone}\nspec: {hub: beacon, endpoint: PRIVATE-MARKER}\n---\n"...)
	return c, base, b, resources
}

func TestRepositorySeparation(t *testing.T) {
	for _, access := range []string{"read", "write"} {
		c, _, _, resources := repoFixture(t, access)
		secrets := map[string]bool{}
		for _, o := range resources {
			b, err := json.Marshal(o)
			if err != nil {
				t.Fatal(err)
			}
			raw := string(b)
			if o.Metadata.Labels[InstanceLabel] != c.Cluster.Trust.SystemUID || strings.Contains(raw, `"*"`) || o.Metadata.Namespace == c.GitOps.WorkloadNamespace {
				t.Fatal("unisolated authority", o.Kind)
			}
			if o.Kind == "Secret" {
				if o.Fields["immutable"] != true || o.Metadata.Namespace != RepositoryNamespace {
					t.Fatal("misplaced credentials")
				}
				data := o.Fields["data"].(kubernetes.Fields)
				if len(data) != 3 || data["repository"] != base64.StdEncoding.EncodeToString([]byte(c.GitOps.Repository)) {
					t.Fatal("unexpected credential projection")
				}
				secrets[o.Metadata.Name] = true
			} else if strings.Contains(raw, base64.StdEncoding.EncodeToString([]byte("fixture-reader"))) || strings.Contains(raw, base64.StdEncoding.EncodeToString([]byte("fixture-writer"))) {
				t.Fatal("credentials in non-secret object")
			}
			if o.Kind == "Role" && o.Metadata.Namespace == c.GitOps.SyncNamespace {
				rules := o.Fields["rules"].([]kubernetes.Fields)
				if len(rules) != 2 || strings.Contains(raw, "secrets") || strings.Contains(raw, "patch") {
					t.Fatal("excessive runtime permissions")
				}
				for _, rule := range rules {
					if strings.Join(rule["verbs"].([]string), ",") != "get" || strings.Join(rule["resourceNames"].([]string), ",") != Binding {
						t.Fatal("unnamed runtime reads")
					}
				}
			}
			if o.Kind == "OCIRepository" && (!strings.Contains(raw, c.Charts+"/dashboard") || !strings.Contains(raw, c.Applications["console"].Repository.ChartDigest) || !strings.Contains(raw, `"operation":"copy"`)) {
				t.Fatal("missing chart pin")
			}
		}
		if !secrets[RepositoryReader] || secrets[RepositoryWriter] != (access == "write") || len(secrets) != map[string]int{"read": 1, "write": 2}[access] {
			t.Fatal("wrong role keys")
		}
		c.GitOps.SyncNamespace = RepositoryNamespace
		if CheckRepositoryClient(c) == nil {
			t.Fatal("accepted colliding namespaces")
		}
	}
}

func isolatedBuild(t *testing.T, o kubernetes.Object) func([]byte) ([]byte, error) {
	t.Helper()
	if _, err := exec.LookPath("flux"); err != nil {
		t.Skip("flux CLI unavailable")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "repo")
	if err := os.MkdirAll(filepath.Join(src, "any structure"), 0700); err != nil {
		t.Fatal(err)
	}
	binding := filepath.Join(dir, "binding.yaml")
	b, err := kubernetes.YAML([]kubernetes.Object{o})
	if err != nil || os.WriteFile(binding, b, 0600) != nil {
		t.Fatal("binding unavailable")
	}
	return func(data []byte) ([]byte, error) {
		if err := os.WriteFile(filepath.Join(src, "any structure", "together.yaml"), data, 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "flux", "build", "kustomization", o.Metadata.Name, "--namespace", o.Metadata.Namespace, "--dry-run", "--in-memory-build", "--kustomization-file", binding, "--path", src)
		cmd.Env = []string{"HOME=" + dir, "KUBECONFIG=/dev/null", "PATH=" + os.Getenv("PATH"), "LC_ALL=C"}
		return cmd.CombinedOutput()
	}
}

func TestIsolatedTranslation(t *testing.T) {
	for _, access := range []string{"read", "write"} {
		c, base, doc, objects := repoFixture(t, access)
		core := BindingResources(c, nil, nil)
		ordinary := isolatedBuild(t, core[len(core)-1])
		data := bytes.Join([][]byte{base, doc}, nil)
		output, err := ordinary(data)
		if err != nil || !bytes.Contains(output, []byte("ordinary-payload")) || bytes.Contains(output, []byte("console")) || bytes.Contains(output, []byte("PRIVATE-MARKER")) {
			t.Fatal("bad ordinary translation", err, string(output))
		}
		build := isolatedBuild(t, objects[len(objects)-1])
		output, err = build(data)
		if err != nil {
			t.Fatal(err, string(output))
		}
		if bytes.Contains(output, []byte("PRIVATE-MARKER")) || bytes.Contains(output, []byte("ordinary-payload")) || bytes.Contains(output, []byte("Keyring")) {
			t.Fatal("crossed source boundary")
		}
		var release kubernetes.Object
		d := yaml.NewDecoder(bytes.NewReader(bytes.TrimSuffix(output, []byte("---\n"))))
		if d.Decode(&release) != nil || d.Decode(&kubernetes.Object{}) != io.EOF || release.Kind != "HelmRelease" || release.Metadata.Namespace != RepositoryNamespace || release.Metadata.Name != "console" {
			t.Fatal("wrong deployment", string(output))
		}
		spec := release.Fields["spec"].(kubernetes.Fields)
		values := spec["values"].(kubernetes.Fields)
		git := values["git"].(kubernetes.Fields)
		if values["binding"] != "sync/chomage" || git["readerSecret"] != RepositoryReader || git["writerSecret"] != map[string]string{"read": "", "write": RepositoryWriter}[access] || spec["serviceAccountName"] != RepositoryInstaller || spec["chartRef"].(kubernetes.Fields)["name"] != RepositoryBinding {
			t.Fatal("incorrect binding", string(output))
		}
		if _, err := exec.LookPath("helm"); err == nil {
			b, _ := yaml.Marshal(values)
			cmd := exec.CommandContext(t.Context(), "helm", "template", "console", "../dashboard/chart", "--namespace", RepositoryNamespace, "--kube-version", "1.37.1", "-f", "-")
			cmd.Env = []string{"HOME=" + t.TempDir(), "KUBECONFIG=/dev/null", "PATH=" + os.Getenv("PATH")}
			cmd.Stdin = bytes.NewReader(b)
			rendered, e := cmd.CombinedOutput()
			if e != nil || !bytes.Contains(rendered, []byte("kind: Deployment")) || bytes.Contains(rendered, []byte("kind: Secret")) || bytes.Contains(rendered, []byte(RepositoryWriter)) != (access == "write") {
				t.Fatal("dashboard chart contract", e, string(rendered))
			}
		}
		updated, err := build(bytes.Replace(data, []byte("memory: 32Mi"), []byte("memory: 48Mi"), 1))
		if err != nil || !bytes.Contains(updated, []byte("memory: 48Mi")) {
			t.Fatal("sizing not reconciled", err)
		}
		for _, swap := range [][2]string{{"name: console", "name: other"}, {"package: dashboard", "package: other"}, {"version: 1.0.0", "version: 1.1.0"}, {"access: " + access, "access: other"}, {"sha256:bbbb", "sha256:cccc"}, {"sha256:aaaa", "sha256:cccc"}, {"registry.example.invalid/chomage", "untrusted.invalid/chomage"}, {"  values:", "  values:\n    git: {writerSecret: forged}"}, {"  values:", "  kubeConfig: {secretRef: {name: stolen}}\n  values:"}} {
			changed := bytes.Replace(doc, []byte(swap[0]), []byte(swap[1]), 1)
			if bytes.Equal(doc, changed) {
				t.Fatal("unchanged", swap)
			}
			if _, err = build(bytes.Join([][]byte{base, changed}, nil)); err == nil {
				t.Fatal("unauthorized release", swap)
			}
		}
		invalidNative := []byte("---\napiVersion: helm.toolkit.fluxcd.io/v2\nkind: HelmRelease\nmetadata: {name: override}\nspec: {}\n")
		if _, err = build(bytes.Join([][]byte{data, invalidNative}, nil)); err == nil {
			t.Fatal("direct release")
		}
		removed, err := build(bytes.TrimSuffix(base, []byte("---\n")))
		if err != nil || bytes.Contains(removed, []byte("kind: HelmRelease")) {
			t.Fatal("removal didn't yield an empty target", err, string(removed))
		}
	}
}
