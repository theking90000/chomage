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
	base, _ := splitFixture(t)
	app := base.Applications["welcome"]
	app.Digest = "sha256:" + strings.Repeat("a", 64)
	base.Applications["welcome"] = app
	api := ApplicationAPI{Repository: "registry.example.org/project/http", Digest: app.Digest, Definitions: []string{string(raw)}}
	base.ApplicationAPIs = map[string]ApplicationAPI{"welcome": api}
	f, err := Split(base)
	if err != nil {
		t.Fatal(err)
	}
	spec := map[string]any{"message": "welcome", "enabled": true, "translations": map[string]any{"fr": "hello"}}
	if _, err := f.StageDeclaration(id, spec); err != nil {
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
	k := c.Catalog().Lookup(catalog.GroupKind(id.GroupKind()))
	if k.APIVersion() != "http.example.org/v1alpha1" || k.Resource != "httpmessages" || id.GroupKind().APIVersion() != "" ||
		len(roundTrip.untyped) != 1 || roundTrip.untyped[0].ID() != id || !reflect.DeepEqual(roundTrip.untyped[0].Spec, spec) {
		t.Fatal("schema-only declaration lost")
	}
	roundTrip.ApplicationAPIs["welcome"].Definitions[0] = "invalid"
	if _, err := Split(roundTrip); err == nil {
		t.Fatal("reused a stale catalog after a definition changed")
	}
	rule := editorapi.PermissionRule{APIGroups: []string{group}, Resources: []string{"httpmessages"}, Verbs: []string{"patch"}}
	if err := validatePermissionRule(rule, c.Catalog(), false); err != nil {
		t.Fatal(err)
	}
	rule.APIGroups = []string{CoreGroup}
	if validatePermissionRule(rule, c.Catalog(), false) == nil {
		t.Fatal("accepted HTTP resource in core group")
	}
	rule.APIGroups, rule.Resources = []string{group}, []string{"*"}
	if validatePermissionRule(rule, c.Catalog(), false) == nil {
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
		if _, err := f.Draft(); err == nil || strings.Contains(err.Error(), "UNPRINTABLE") {
			t.Fatal("invalid HTTP message accepted or leaked", err)
		}
	}
}

func TestApplicationAPIBoundaries(t *testing.T) {
	raw, err := os.ReadFile("../../applications/http/chart/crds/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	base, _ := splitFixture(t)
	app := base.Applications["welcome"]
	app.Digest = "sha256:" + strings.Repeat("a", 64)
	base.Applications["welcome"] = app
	valid := ApplicationAPI{Repository: "registry.example.org/project/http", Digest: app.Digest, Definitions: []string{string(raw)}}
	for _, change := range []func(*ApplicationAPI){
		func(a *ApplicationAPI) { a.Repository += "/other" },
		func(a *ApplicationAPI) { a.Digest = "sha256:" + strings.Repeat("b", 64) },
		func(a *ApplicationAPI) { a.Controller = true },
		func(a *ApplicationAPI) { a.Definitions = nil },
		func(a *ApplicationAPI) {
			a.Definitions = []string{strings.ReplaceAll(string(raw), "http.example.org", "networking.chomage.dev")}
		},
		func(a *ApplicationAPI) {
			a.Definitions = []string{strings.ReplaceAll(string(raw), "http.example.org", "rbac.authorization.k8s.io")}
		},
		func(a *ApplicationAPI) {
			a.Definitions = []string{strings.Replace(string(raw), "metadata:", "metadata:\n  finalizers: [unexpected]", 1)}
		},
	} {
		api := valid
		change(&api)
		base.ApplicationAPIs = map[string]ApplicationAPI{"welcome": api}
		if _, err := Split(base); err == nil {
			t.Fatal("accepted invalid ApplicationAPI")
		}
	}
	if _, err := ApplicationCatalog(map[string]ApplicationAPI{"first": valid, "second": valid}); err == nil {
		t.Fatal("accepted multiple owners")
	}
}
