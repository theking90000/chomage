package intent

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"go.yaml.in/yaml/v3"
)

func TestSchemaOnlyDeclaration(t *testing.T) {
	const group = "http.example.org"
	id := ResourceID{group, "HTTPMessage", "welcome"}
	if id.GroupKind().APIVersion() != "" {
		t.Fatal("test API shipped in the distribution")
	}
	raw, err := os.ReadFile("../../applications/http/chart/crds/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	selected, err := DistributionCatalog().Extend(map[string][]string{"welcome": {string(raw)}})
	if err != nil {
		t.Fatal(err)
	}
	_, f := splitFixture(t)
	spec := map[string]any{"message": "welcome", "enabled": true, "translations": map[string]any{"fr": "hello"}}
	if _, err := f.StageDeclarationWithCatalog(selected, id, spec); err != nil {
		t.Fatal(err)
	}
	c, err := f.Compile()
	if err != nil {
		t.Fatal(err)
	}
	if again, err := f.Compile(); err != nil || !reflect.DeepEqual(c, again) {
		t.Fatal("reloading a checkout changed its configuration", err)
	}
	next, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	roundTrip, err := next.Compile()
	if err != nil {
		t.Fatal(err)
	}
	k := selected.Lookup(catalog.GroupKind(id.GroupKind()))
	if k.APIVersion() != "http.example.org/v1alpha1" || k.Resource != "httpmessages" || id.GroupKind().APIVersion() != "" ||
		len(roundTrip.untyped) != 1 || roundTrip.untyped[0].ID() != id || !reflect.DeepEqual(roundTrip.untyped[0].Spec, spec) {
		t.Fatal("schema-only declaration lost")
	}
	if got := c.ExternalKinds(); len(got) != 1 || got[0].APIVersion() != k.APIVersion() || got[0].Kind != id.Kind {
		t.Fatalf("incorrect requested versions: %v", got)
	}
	if err := roundTrip.ValidateExternal(selected); err != nil {
		t.Fatal(err)
	}
	if c.ValidateExternal(DistributionCatalog()) == nil {
		t.Fatal("strict validation accepted a missing schema")
	}
	rule := editorapi.PermissionRule{APIGroups: []string{group}, Resources: []string{"httpmessages"}, Verbs: []string{"patch"}}
	if validatePermissionRule(rule, schemas, true) != nil || validatePermissionRule(rule, schemas, false) == nil {
		t.Fatal("deferred and strict validation must distinguish unresolved targets")
	}
	if err := validatePermissionRule(rule, selected, false); err != nil {
		t.Fatal(err)
	}
	rule.APIGroups = []string{CoreGroup}
	if validatePermissionRule(rule, selected, false) == nil {
		t.Fatal("accepted HTTP resource in core group")
	}
	rule.APIGroups, rule.Resources = []string{group}, []string{"*"}
	if validatePermissionRule(rule, selected, false) == nil || validatePermissionRule(rule, schemas, true) == nil {
		t.Fatal("wildcard expanded into an external API")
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
		if err := f.StageSpecs(map[ResourceID]*yaml.Node{id: &node}); err != nil {
			t.Fatal(err)
		}
		updated, err := f.Draft()
		if err != nil {
			t.Fatal("schema validation should be deferred", err)
		}
		if err := updated.ValidateExternal(selected); err == nil || strings.Contains(err.Error(), "UNPRINTABLE") {
			t.Fatal("invalid HTTP message accepted or leaked", err)
		}
	}
}

func TestExternalEnvelope(t *testing.T) {
	example, err := os.ReadFile("../../applications/http/examples/hello.yaml")
	if err != nil {
		t.Fatal(err)
	}
	_, f := splitFixture(t)
	f["first.yaml"] = example
	if _, err := f.Compile(); err != nil {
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
		if _, err := f.Draft(); err == nil {
			t.Fatalf("invalid envelope accepted after %q -> %q", change[0], change[1])
		}
	}
}
