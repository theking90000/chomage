package intent

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/distribution"
)

func TestSchemaOnlyDeclaration(t *testing.T) {
	const group = "http.example.org"
	id := ResourceID{group, "HTTPMessage", "welcome"}
	if id.GroupKind().APIVersion() != "" {
		t.Fatal("test API shipped in the distribution")
	}
	// Simulate a different build selection for this non-parallel test.
	selected := distribution.Schemas()
	raw, err := os.ReadFile("../../applications/http/testdata/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	selected["http/crds/httpmessages.yaml"] = raw
	alternative, err := catalog.New(selected)
	if err != nil {
		t.Fatal(err)
	}
	official := schemas
	t.Cleanup(func() { schemas = official })
	schemas = alternative
	_, f := splitFixture(t)
	spec := map[string]any{"message": "welcome", "tolerateControlPlane": true, "headers": map[string]any{"X-Test": "hello"}}
	if _, err := f.StageDeclaration(id, spec); err != nil {
		t.Fatal(err)
	}
	c, err := f.Compile()
	if err != nil {
		t.Fatal(err)
	}
	next, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	roundTrip, err := next.Compile()
	if err != nil {
		t.Fatal(err)
	}
	if id.GroupKind().APIVersion() != "http.example.org/v1alpha1" || ResourceName(group, id.Kind) != "httpmessages" ||
		len(roundTrip.untyped) != 1 || roundTrip.untyped[0].ID() != id || !reflect.DeepEqual(roundTrip.untyped[0].Spec, spec) {
		t.Fatal("schema-only declaration lost")
	}
	rule := editorapi.PermissionRule{APIGroups: []string{group}, Resources: []string{"httpmessages"}, Verbs: []string{"patch"}}
	if err := validatePermissionRule(rule); err != nil {
		t.Fatal(err)
	}
	rule.APIGroups = []string{CoreGroup}
	if validatePermissionRule(rule) == nil {
		t.Fatal("accepted HTTP resource in core group")
	}
	for _, bad := range []map[string]any{
		{}, {"message": ""}, {"message": 1}, {"message": "hello", "tolerateControlPlane": "true"},
		{"message": "hello", "headers": map[string]any{"X-Test": true}},
		{"message": "UNPRINTABLE", "unknown": "UNPRINTABLE"},
	} {
		if err := f.Put(id.Kind, id.Name, "message.yaml", bad); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Draft(); err == nil || strings.Contains(err.Error(), "UNPRINTABLE") {
			t.Fatal("invalid HTTP message accepted or leaked", err)
		}
	}
}
