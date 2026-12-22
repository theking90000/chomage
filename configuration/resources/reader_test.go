package resources

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/catalog"
)

func httpReader(t *testing.T) Reader {
	t.Helper()
	definition, err := os.ReadFile("../../applications/http/chart/crds/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c, err := catalog.New(map[string][]byte{"httpmessages.yaml": definition})
	if err != nil {
		t.Fatal(err)
	}
	return Reader{Catalog: c}
}

const message = `apiVersion: http.example.org/v1alpha1
kind: HTTPMessage
metadata: {name: welcome}
spec: {message: "Hi", enabled: true}
`

func TestPendingVersion(t *testing.T) {
	r := httpReader(t)
	// The next version may give an existing property a different type.
	quoted := strings.Replace(message, "enabled: true", "enabled: 'true'", 1)
	files := Files{"messages.yaml": []byte(quoted)}
	if _, err := r.Parse(files); err == nil {
		t.Fatal("accepted a quoted boolean under a known schema")
	}
	pending := strings.Replace(quoted, "v1alpha1", "v2", 1)
	files["messages.yaml"] = []byte(pending)
	if specs, err := r.Specs(files, r.Catalog); err != nil || len(specs) != 0 {
		t.Fatal("exposed or rejected a pending version", err)
	}
	if specs, err := r.Specs(files, nil); err != nil || len(specs) != 1 {
		t.Fatal("missing authored document", err)
	}
	id := ResourceID{"http.example.org", "HTTPMessage", "welcome"}
	if err := r.Put(files, id, "unused.yaml", map[string]string{"message": "updated"}); err == nil || string(files["messages.yaml"]) != pending {
		t.Fatal("rewrote a pending declaration with the available version")
	}
	files["other.yaml"] = []byte(message)
	if path, err := r.Lookup(files, id); err == nil || path != "" {
		t.Fatal("a version difference masked a duplicate identity")
	}
}

func TestPlacement(t *testing.T) {
	r := httpReader(t)
	parent := ResourceID{Group: "http.example.org", Kind: "HTTPMessage"}
	r.Parent = func(ResourceID, []byte) (ResourceID, error) { return parent, nil }
	unknown := strings.Replace(message, "http.example.org", "another.example.org", 1)
	files := Files{"folder/notes.yaml": []byte(message), "other.yaml": []byte(unknown)}
	id := ResourceID{"http.example.org", "HTTPMessage", "followup"}
	spec := map[string]string{"message": "Hello"}
	path, err := r.StageDeclaration(files, r.Catalog, id, spec)
	if err != nil || path != "folder/notes.yaml" || !bytes.HasPrefix(files[path], []byte(message+"---\n")) || string(files["other.yaml"]) != unknown {
		t.Fatal("incorrect parent placement", path, err)
	}
	id.Name = "last"
	if _, err := r.StageDeclaration(files, r.Catalog, id, spec); err == nil {
		t.Fatal("picked an ambiguous parent")
	}
	parent = ResourceID{}
	if path, err := r.StageDeclaration(files, r.Catalog, id, spec); err != nil || path != "last.yaml" {
		t.Fatal("missing parent selected an existing document", path, err)
	}
}
