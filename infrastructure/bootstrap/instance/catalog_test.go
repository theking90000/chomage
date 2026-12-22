package instance

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/distribution"
)

func TestSchemaOnlyDeclaration(t *testing.T) {
	const group = "http.example.org"
	id := resources.ResourceID{Group: group, Kind: "HTTPMessage", Name: "welcome"}
	if distribution.Catalog().Lookup(id.GroupKind()).APIVersion() != "" {
		t.Fatal("test API shipped in the distribution")
	}
	raw, err := os.ReadFile("../../../applications/http/chart/crds/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	selected, err := distribution.Catalog().Extend(map[string][]string{"welcome": {string(raw)}})
	if err != nil {
		t.Fatal(err)
	}
	_, f := splitFixture(t)
	spec := map[string]any{"message": "welcome", "enabled": true, "translations": map[string]any{"fr": "hello"}}
	if _, err := reader.StageDeclaration(f, selected, id, spec); err != nil {
		t.Fatal(err)
	}
	c, err := Compile(f)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := Compile(f); err != nil || !reflect.DeepEqual(c, again) {
		t.Fatal("reloading a checkout changed its configuration", err)
	}
	next, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	roundTrip, err := Compile(next)
	if err != nil {
		t.Fatal(err)
	}
	k := selected.Lookup(id.GroupKind())
	if k.APIVersion() != "http.example.org/v1alpha1" || k.Resource != "httpmessages" || distribution.Catalog().Lookup(id.GroupKind()).APIVersion() != "" ||
		len(roundTrip.untyped) != 1 || roundTrip.untyped[0].ID() != id || !reflect.DeepEqual(roundTrip.untyped[0].Spec, spec) {
		t.Fatal("schema-only declaration lost")
	}
	if got := c.ExternalKinds(); len(got) != 1 || got[0].APIVersion() != k.APIVersion() || got[0].Kind != id.Kind {
		t.Fatalf("incorrect requested versions: %v", got)
	}
	if err := roundTrip.ValidateExternal(selected); err != nil {
		t.Fatal(err)
	}
	if c.ValidateExternal(distribution.Catalog()) == nil {
		t.Fatal("strict validation accepted a missing schema")
	}
	for _, bad := range []map[string]any{
		{}, {"message": ""}, {"message": 1}, {"message": "hello", "enabled": "true"},
		{"message": "hello", "translations": map[string]any{"fr": true}},
		{"message": "UNPRINTABLE", "unknown": "UNPRINTABLE"},
	} {
		var node yaml.Node
		if err := node.Encode(bad); err != nil {
			t.Fatal(err)
		}
		if err := reader.StageSpecs(f, map[resources.ResourceID]*yaml.Node{id: &node}); err != nil {
			t.Fatal(err)
		}
		updated, err := Draft(f)
		if err != nil {
			t.Fatal("schema validation should be deferred", err)
		}
		if err := updated.ValidateExternal(selected); err == nil || strings.Contains(err.Error(), "UNPRINTABLE") {
			t.Fatal("invalid HTTP message accepted or leaked", err)
		}
	}
}

func TestExternalEnvelope(t *testing.T) {
	example, err := os.ReadFile("../../../applications/http/examples/hello.yaml")
	if err != nil {
		t.Fatal(err)
	}
	_, f := splitFixture(t)
	f["first.yaml"] = example
	if _, err := Compile(f); err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{
		{"http.example.org", "chomage.dev"},
		{"http.example.org", "networking.chomage.dev"},
		{"http.example.org", "rbac.authorization.k8s.io"},
		{"http.example.org", "example"},
		{"/v1alpha1", ""},
		{"/v1alpha1", "/v1/alpha1"},
		{"HTTPMessage", "HTTP/Message"},
		{"name: hello", "name: hello\n  namespace: other"},
		{"name: hello", "name: hello\nstatus: {}"},
		{"message: Hello!", "message: Hello!\n  message: other"},
	} {
		f["first.yaml"] = []byte(strings.Replace(string(example), change[0], change[1], 1))
		if _, err := Draft(f); err == nil {
			t.Fatalf("invalid envelope accepted after %q -> %q", change[0], change[1])
		}
	}
}
