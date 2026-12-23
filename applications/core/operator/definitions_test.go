package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/core/definitions"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

func markDefinitionsReady(t *testing.T, api client.Client, app *object, digest string) {
	t.Helper()
	for _, kind := range []string{"OCIRepository", "Kustomization"} {
		o := controller.Resource(kind)
		if err := api.Get(t.Context(), client.ObjectKey{Namespace: app.GetNamespace(), Name: definitions.Name(app.GetName())}, o); err != nil {
			t.Fatal(err)
		}
		if !ownedByApplication(o, app) || o.GetLabels()[coreapi.ApplicationUIDLabel] != string(app.GetUID()) {
			t.Fatal("unowned definition source")
		}
		o.SetGeneration(2)
		status := fields{"observedGeneration": int64(2), "conditions": []any{fields{"type": "Ready", "status": "True", "observedGeneration": int64(2)}}}
		if kind == "OCIRepository" {
			status["artifact"] = fields{"revision": digest}
		} else {
			status["lastAppliedRevision"] = digest
			status["inventory"] = fields{"entries": []any{}}
		}
		o.Object["status"] = status
		if err := api.Update(t.Context(), o); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDefinitionDelivery(t *testing.T) {
	app := controller.Resource("Application")
	app.SetName("web")
	app.SetUID(testApplicationUID)
	app.SetNamespace(coreapi.DefaultWorkloads)
	app.Object["spec"] = fields{"package": fields{"registry": "packages", "name": "charts/http"}, "version": "1.0.0"}
	api := fake.NewClientBuilder().Build()
	c := applicationController{Client: api, live: api}
	r := coreapi.Registry{Repository: "registry.example.org/team", Credential: "login"}
	digest := "sha256:" + strings.Repeat("a", 64)
	path := r.Repository + "/charts/http"
	run := func(want string) {
		t.Helper()
		got, err := c.reconcileDefinitions(t.Context(), app, testApplicationUID, r, path, digest)
		if got != want || err != nil {
			t.Fatalf("expected %q, got %q (%v)", want, got, err)
		}
	}
	run("WaitingForDefinitions")
	key := client.ObjectKey{Namespace: app.GetNamespace(), Name: definitions.Name(app.GetName())}
	read := func(kind string) *object {
		o := controller.Resource(kind)
		if err := api.Get(t.Context(), key, o); err != nil {
			t.Fatal(err)
		}
		return o
	}
	spec := read("OCIRepository").Object["spec"].(fields)
	if spec["url"] != "oci://"+path || spec["secretRef"].(fields)["name"] != coreapi.ChartSecret("packages") || spec["ref"].(fields)["digest"] != digest || spec["ignore"] != definitions.Ignore || spec["layerSelector"].(fields)["operation"] != "extract" {
		t.Fatal("unexpected chart selection")
	}
	ks := read("Kustomization").Object["spec"].(fields)
	if ks["prune"] != false || ks["deletionPolicy"] != "Orphan" || ks["sourceRef"].(fields)["name"] != key.Name || ks["serviceAccountName"] != coreapi.DefinitionInstaller {
		t.Fatal("unexpected CRD delivery scope")
	}
	markDefinitionsReady(t, api, app, digest)
	src, sync := read("OCIRepository"), read("Kustomization")
	run("")
	if read("OCIRepository").GetResourceVersion() != src.GetResourceVersion() || read("Kustomization").GetResourceVersion() != sync.GetResourceVersion() {
		t.Fatal("converged objects were rewritten")
	}
	sync.SetOwnerReferences(nil)
	if err := api.Update(t.Context(), sync); err != nil {
		t.Fatal(err)
	}
	digest = "sha256:" + strings.Repeat("b", 64)
	run("DefinitionOwnershipConflict")
	if read("OCIRepository").GetResourceVersion() != src.GetResourceVersion() {
		t.Fatal("updated the definition source behind a foreign sync")
	}
}

// Exercise Flux's own ignore matcher and Kustomization generator offline.
// Helm templates and dependency CRDs must never reach the privileged sync.
func TestFluxDefinitionBuild(t *testing.T) {
	for _, tool := range []string{"flux", "tar"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " unavailable")
		}
	}
	tmp := t.TempDir()
	run := func(tool string, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), tool, args...)
		cmd.Env = []string{"HOME=" + tmp, "PATH=" + os.Getenv("PATH"), "LC_ALL=C", "KUBECONFIG=" + os.DevNull}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return out
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	chart := filepath.Join(tmp, "chart")
	check(os.Mkdir(chart, 0700))
	check(os.CopyFS(filepath.Join(chart, "http"), os.DirFS("../../http/chart")))
	for _, name := range []string{"http/charts/other/crds/nested.yaml", "http/crds/kustomization.yaml", "http/crds/.hidden.yaml", "http/crds/sub/other.yaml"} {
		path := filepath.Join(chart, name)
		check(os.MkdirAll(filepath.Dir(path), 0700))
		check(os.WriteFile(path, []byte("not a manifest"), 0600))
	}
	const instance = "9d1c26df-b04f-4e16-adf5-5bcfaf045d1f"
	name := definitions.Name("web")
	ks := controller.Resource("Kustomization")
	ks.SetName(name)
	ks.SetNamespace(coreapi.DefaultWorkloads)
	ks.Object["spec"] = definitions.Sync("web", testApplicationUID, instance, "")
	manifest := filepath.Join(tmp, "ks.yaml")
	raw, err := json.Marshal(ks.Object)
	check(err)
	check(os.WriteFile(manifest, raw, 0600))
	build := func() string {
		t.Helper()
		dir := t.TempDir()
		bundle := filepath.Join(tmp, "source.tgz")
		run("flux", "build", "artifact", "--path", chart, "--output", bundle, "--ignore-paths", strings.ReplaceAll(strings.TrimSpace(definitions.Ignore), "\n", ","))
		run("tar", "-xzf", bundle, "-C", dir)
		return string(run("flux", "build", "kustomization", name, "--namespace", coreapi.DefaultWorkloads, "--dry-run", "--in-memory-build", "--kustomization-file", manifest, "--path", dir))
	}
	out := build()
	var def fields
	check(yaml.Unmarshal([]byte(out), &def))
	labels := def["metadata"].(fields)["labels"].(fields)
	if strings.Count(out, "apiVersion:") != 1 || def["kind"] != "CustomResourceDefinition" || labels[coreapi.ApplicationUIDLabel] != testApplicationUID || labels["kustomize.toolkit.fluxcd.io/name"] != name {
		t.Fatal("unexpected Flux build", out)
	}
	check(os.Remove(filepath.Join(chart, "http/crds/httpmessages.yaml")))
	if empty := strings.TrimSpace(build()); empty != "" {
		t.Fatal("empty inventory", empty)
	}
}
