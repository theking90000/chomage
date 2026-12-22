package transactions

import (
	"bytes"
	"maps"
	"os"
	"testing"

	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/resources"
)

func httpReader(t *testing.T) resources.Reader {
	t.Helper()
	crd, err := os.ReadFile("../../applications/http/chart/crds/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	schemas, err := catalog.New(map[string][]byte{"httpmessages.yaml": crd})
	if err != nil {
		t.Fatal(err)
	}
	return resources.Reader{Catalog: schemas}
}

func TestPatchAlongsidePendingVersion(t *testing.T) {
	reader := httpReader(t)
	const pending = `apiVersion: http.example.org/v2
kind: HTTPMessage
metadata: {name: later}
spec: {message: Later}
`
	const path = "nested/messages.yaml"
	files := resources.Files{path: []byte(pending + `---
apiVersion: http.example.org/v1alpha1
kind: HTTPMessage
metadata: {name: hello}
spec:
  message: "Hello" # greeting
  translations: {de: Hallo}
`)}
	patch := Operation{Op: "patch", Group: "http.example.org", Kind: "HTTPMessage", Name: "hello",
		Patch: map[string]any{"message": "Welcome", "translations": map[string]any{"de": nil, "fr": "Bienvenue"}}}
	edited, err := Stage(reader, files, reader.Catalog, []Operation{patch})
	if err != nil || len(edited) != 1 || !edited[patch.Identity()] {
		t.Fatal("expected one edited resource", err)
	}
	if !bytes.HasPrefix(files[path], []byte(pending)) || !bytes.Contains(files[path], []byte(`"Welcome" # greeting`)) {
		t.Fatal("changed the neighboring document or lost the quote style or comment")
	}
	specs, err := List(reader, files, reader.Catalog)
	if err != nil || len(specs) != 1 {
		t.Fatal("expected only the selected version", err)
	}
	translations, ok := specs[patch.Identity()]["translations"].(map[string]any)
	if !ok || len(translations) != 1 || translations["fr"] != "Bienvenue" {
		t.Fatal("incorrect nested merge patch")
	}
	before := bytes.Clone(files[path])
	edited, err = Stage(reader, files, reader.Catalog, []Operation{patch})
	if err != nil || !edited[patch.Identity()] || !bytes.Equal(before, files[path]) {
		t.Fatal("an unchanged patch should still identify its target without rewriting it", err)
	}
	patch.Name = "later"
	if _, err := Stage(reader, files, reader.Catalog, []Operation{patch}); err == nil || !bytes.Equal(before, files[path]) {
		t.Fatal("edited an unresolved version")
	}
}

func TestReplaceLastDocument(t *testing.T) {
	reader := httpReader(t)
	raw, err := os.ReadFile("../../applications/http/examples/hello.yaml")
	if err != nil {
		t.Fatal(err)
	}
	files := resources.Files{"message.yaml": raw}
	before := resources.Files{"message.yaml": bytes.Clone(raw)}
	remove := Operation{Op: "delete", Group: "http.example.org", Kind: "HTTPMessage", Name: "hello"}
	create := Operation{Op: "create", Group: remove.Group, Kind: remove.Kind, Name: "wrong/name", Spec: map[string]any{"message": "New"}}
	if edited, err := Stage(reader, files, reader.Catalog, []Operation{remove, create}); err == nil || edited != nil || !maps.EqualFunc(files, before, bytes.Equal) {
		t.Fatal("a failed declaration left a partial transaction")
	}
	create.Name = "welcome"
	edited, err := Stage(reader, files, reader.Catalog, []Operation{remove, create})
	if err != nil || !edited[remove.Identity()] || !edited[create.Identity()] {
		t.Fatal("failed to replace the last document", err)
	}
	specs, err := List(reader, files, reader.Catalog)
	if err != nil || len(specs) != 1 || specs[create.Identity()]["message"] != "New" {
		t.Fatal("expected only the replacement", err)
	}
}
