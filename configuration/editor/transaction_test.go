package editor

import (
	"bytes"
	"maps"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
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
	files := intent.Files{path: []byte(source), "registry.yaml": []byte(`apiVersion: chomage.dev/v1
kind: Registry
metadata: {name: packages}
spec: {repository: registry.example.org/team}
`)}
	move := Operation{Op: "patch", Group: intent.CoreGroup, Kind: "Application", Name: "welcome", Patch: map[string]any{"namespace": "other"}}
	if _, err := Prepare(files, []Operation{move}); err == nil {
		t.Fatal("allowed an in-place namespace change")
	}
	policy := Operation{Op: "create", Group: intent.UpdaterGroup, Kind: "UpdatePolicy", Name: "weekly", Spec: map[string]any{
		"applications": []any{"welcome"}, "mode": "Notify", "interval": "168h", "track": map[string]any{"semver": "minor"},
	}}
	wrong := policy
	wrong.Group = intent.CoreGroup
	if _, err := Prepare(files, []Operation{wrong}); err == nil {
		t.Fatal("created a policy under the wrong API group")
	}
	single, err := Prepare(files, []Operation{policy})
	if err != nil || len(single) != len(files) || !bytes.HasPrefix(single[path], []byte(source+"---\napiVersion: updater.chomage.dev/v1\nkind: UpdatePolicy\n")) {
		t.Fatal("expected policy appended to its Application's stream", err)
	}
	second := Operation{Op: "create", Group: intent.CoreGroup, Kind: "Application", Name: "console", Spec: map[string]any{
		"package": map[string]any{"registry": "packages", "name": "console"}, "version": "1.0.0",
	}}
	policy.Spec["applications"] = []any{"welcome", "console"}
	shared, err := Prepare(files, []Operation{second, policy})
	if err != nil || len(shared) != len(files)+2 || string(shared[path]) != source {
		t.Fatal("shared policy should have its own stream", err)
	}
	remove := Operation{Op: "delete", Group: intent.CoreGroup, Kind: "Registry", Name: "packages"}
	if candidate, err := Prepare(files, []Operation{remove}); err == nil || candidate != nil {
		t.Fatal("allowed dangling package reference")
	}
	update := Operation{Op: "patch", Group: intent.CoreGroup, Kind: "Application", Name: "welcome", Patch: map[string]any{
		"package": map[string]any{"registry": "mirror"}, "version": "1.0.1",
		"values": map[string]any{"replicas": nil, "message": "hello"},
	}}
	create := Operation{Op: "create", Group: intent.CoreGroup, Kind: "Registry", Name: "mirror", Spec: map[string]any{"repository": "mirror.example.org/team"}}
	next, err := Prepare(files, []Operation{remove, update, create})
	if err != nil {
		t.Fatal(err)
	}
	if string(files[path]) != source || files["registry.yaml"] == nil || next["registry.yaml"] != nil ||
		!bytes.HasPrefix(next[path], []byte(cluster)) || !bytes.Contains(next[path], []byte(`"1.0.1" # reviewed release`)) {
		t.Fatal("changed original files, misplaced a document, or lost a comment")
	}
	resources, err := List(next)
	if err != nil {
		t.Fatal(err)
	}
	values := resources[intent.ID("Application", "welcome")]["values"].(map[string]any)
	if len(values) != 1 || values["message"] != "hello" {
		t.Fatal("incorrect merge patch")
	}
	again, err := Prepare(next, []Operation{update})
	if err != nil || !maps.EqualFunc(again, next, bytes.Equal) {
		t.Fatal("repeated patch produced a diff", err)
	}
	last, err := Prepare(next, []Operation{{Op: "delete", Group: intent.CoreGroup, Kind: "Application", Name: "welcome"}})
	if err != nil || string(last[path]) != cluster {
		t.Fatal("deletion changed the neighboring document", err)
	}
}
