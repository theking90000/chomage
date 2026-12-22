package instance

import (
	"bytes"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/configuration/transactions"
	"github.com/theking90000/chomage/distribution"
)

func TestTransaction(t *testing.T) {
	const path = "nested/unsorted.yaml"
	const cluster = `# Retain the whole preceding document
apiVersion: chomage.dev/v1
kind: Cluster
metadata: {name: sample}
spec:
  repository: ssh://git@git.example.org/group/instance.git
  talos: v1.14.8
  kubernetes: v1.37.1
  flux: v2.10.2
`
	const app = `---
apiVersion: chomage.dev/v1
kind: Application
metadata: {name: welcome}
spec:
  package: {registry: packages, name: http}
  version: "1.0.0" # reviewed release
  values:
    replicas: 1
`
	const source = cluster + app
	files := resources.Files{path: []byte(source), "registry.yaml": []byte(`apiVersion: chomage.dev/v1
kind: Registry
metadata: {name: packages}
spec: {repository: registry.example.org/team}
`)}
	move := transactions.Operation{Op: "patch", Group: coreapi.Group, Kind: "Application", Name: "welcome", Patch: map[string]any{"namespace": "other"}}
	if _, err := Prepare(files, []transactions.Operation{move}, distribution.Catalog()); err == nil {
		t.Fatal("allowed an in-place namespace change")
	}
	policy := transactions.Operation{Op: "create", Group: updaterapi.Group, Kind: "UpdatePolicy", Name: "weekly", Spec: map[string]any{
		"applications": []any{"welcome"}, "mode": "Notify", "interval": "168h", "track": map[string]any{"semver": "minor"},
	}}
	wrong := policy
	wrong.Group = coreapi.Group
	if _, err := Prepare(files, []transactions.Operation{wrong}, distribution.Catalog()); err == nil {
		t.Fatal("created a policy under the wrong API group")
	}
	single, err := Prepare(files, []transactions.Operation{policy}, distribution.Catalog())
	if !distribution.Includes("updater") {
		if err == nil || single != nil {
			t.Fatal("created an UpdatePolicy without an updater")
		}
	} else {
		if err != nil || len(single) != len(files) || !bytes.HasPrefix(single[path], []byte(source+"---\napiVersion: updater.chomage.dev/v1\nkind: UpdatePolicy\n")) {
			t.Fatal("expected policy appended to its Application's stream", err)
		}
		second := transactions.Operation{Op: "create", Group: coreapi.Group, Kind: "Application", Name: "console", Spec: map[string]any{
			"package": map[string]any{"registry": "packages", "name": "console"}, "version": "1.0.0",
		}}
		policy.Spec["applications"] = []any{"welcome", "console"}
		shared, err := Prepare(files, []transactions.Operation{second, policy}, distribution.Catalog())
		if err != nil || len(shared) != len(files)+2 || string(shared[path]) != source {
			t.Fatal("shared policy should have its own stream", err)
		}
	}
	remove := transactions.Operation{Op: "delete", Group: coreapi.Group, Kind: "Registry", Name: "packages"}
	if candidate, err := Prepare(files, []transactions.Operation{remove}, distribution.Catalog()); err == nil || candidate != nil {
		t.Fatal("allowed dangling package reference")
	}
	update := transactions.Operation{Op: "patch", Group: coreapi.Group, Kind: "Application", Name: "welcome", Patch: map[string]any{
		"package": map[string]any{"registry": "mirror"}, "version": "1.0.1",
		"values": map[string]any{"replicas": nil, "message": "hello"},
	}}
	create := transactions.Operation{Op: "create", Group: coreapi.Group, Kind: "Registry", Name: "mirror", Spec: map[string]any{"repository": "mirror.example.org/team"}}
	next, err := Prepare(files, []transactions.Operation{remove, update, create}, distribution.Catalog())
	if err != nil {
		t.Fatal(err)
	}
	if string(files[path]) != source || files["registry.yaml"] == nil || next["registry.yaml"] != nil ||
		!bytes.HasPrefix(next[path], []byte(cluster)) || !bytes.Contains(next[path], []byte(`"1.0.1" # reviewed release`)) {
		t.Fatal("changed original files, misplaced a document, or lost a comment")
	}
	resources, err := List(next, nil)
	if err != nil {
		t.Fatal(err)
	}
	values := resources[distribution.ID("Application", "welcome")]["values"].(map[string]any)
	if len(values) != 1 || values["message"] != "hello" {
		t.Fatal("incorrect merge patch")
	}
	again, err := Prepare(next, []transactions.Operation{update}, distribution.Catalog())
	if err != nil || !maps.EqualFunc(again, next, bytes.Equal) {
		t.Fatal("repeated patch produced a diff", err)
	}
	last, err := Prepare(next, []transactions.Operation{{Op: "delete", Group: coreapi.Group, Kind: "Application", Name: "welcome"}}, distribution.Catalog())
	if err != nil || string(last[path]) != cluster {
		t.Fatal("deletion changed the neighboring document", err)
	}
}

func TestEditWithPendingAPIs(t *testing.T) {
	cluster, err := os.ReadFile("../../../tests/fixtures/offline/chomage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	example, err := os.ReadFile("../../../applications/http/examples/hello.yaml")
	if err != nil {
		t.Fatal(err)
	}
	crd, err := os.ReadFile("../../../applications/http/chart/crds/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	selected, err := distribution.Catalog().Extend(map[string][]string{"http": {string(crd)}})
	if err != nil {
		t.Fatal(err)
	}
	pending := []byte(strings.Replace(string(example), "/v1alpha1", "/v2", 1))
	files := resources.Files{"cluster.yaml": cluster, "pending.yaml": pending}
	unresolved := resources.ResourceID{Group: "http.example.org", Kind: "HTTPMessage", Name: "hello"}
	if all, err := List(files, nil); err != nil || all[unresolved] == nil {
		t.Fatal("missing authored document", err)
	}
	if live, err := List(files, selected); err != nil || live[unresolved] != nil {
		t.Fatal("reported an external resource as another version", err)
	}
	ordinary := transactions.Operation{Op: "create", Group: coreapi.Group, Kind: "Registry", Name: "local", Spec: map[string]any{"repository": "registry.example.org/team"}}
	files, err = Prepare(files, []transactions.Operation{ordinary}, distribution.Catalog())
	if err != nil {
		t.Fatal("pending API blocked an ordinary edit", err)
	}
	create := transactions.Operation{Op: "create", Group: "http.example.org", Kind: "HTTPMessage", Name: "welcome", Spec: map[string]any{"message": "Hi"}}
	if _, err := Prepare(files, []transactions.Operation{create}, distribution.Catalog()); err == nil {
		t.Fatal("created a resource without its schema")
	}
	files, err = Prepare(files, []transactions.Operation{create}, selected)
	if err != nil {
		t.Fatal(err)
	}
	patch := transactions.Operation{Op: "patch", Group: create.Group, Kind: create.Kind, Name: create.Name, Patch: map[string]any{"message": false}}
	if _, err := Prepare(files, []transactions.Operation{patch}, selected); err == nil {
		t.Fatal("invalid edit accepted")
	}
	patch.Patch["message"] = "Updated"
	if _, err := Prepare(files, []transactions.Operation{patch}, distribution.Catalog()); err == nil {
		t.Fatal("patched a resource without its schema")
	}
	files, err = Prepare(files, []transactions.Operation{patch}, selected)
	if err != nil {
		t.Fatal(err)
	}
	patch.Name = "hello"
	if _, err := Prepare(files, []transactions.Operation{patch}, selected); err == nil {
		t.Fatal("used the wrong version for an edit")
	}
	patch.Op, patch.Patch = "delete", nil
	if _, err := Prepare(files, []transactions.Operation{patch}, selected); err == nil {
		t.Fatal("deleted an unresolved version")
	}
	remove := transactions.Operation{Op: "delete", Group: create.Group, Kind: create.Kind, Name: create.Name}
	files, err = Prepare(files, []transactions.Operation{remove}, selected)
	if err != nil || !bytes.Equal(files["pending.yaml"], pending) {
		t.Fatal("pending document changed", err)
	}
}
