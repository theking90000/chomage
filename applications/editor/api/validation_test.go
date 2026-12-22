package editorapi

import (
	"os"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/catalog"
)

func TestExternalTargets(t *testing.T) {
	raw, err := os.ReadFile("../../core/crds/applications.yaml")
	if err != nil {
		t.Fatal(err)
	}
	schemas, err := catalog.New(map[string][]byte{"applications.yaml": raw})
	if err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile("../../http/chart/crds/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	selected, err := schemas.Extend(map[string][]string{"welcome": {string(raw)}})
	if err != nil {
		t.Fatal(err)
	}
	const group = "http.example.org"
	p := Permission{Application: "welcome", Rules: []PermissionRule{{
		APIGroups: []string{group}, Resources: []string{"httpmessages"}, Verbs: []string{"patch"},
	}}}
	if p.ValidateDeclaration(schemas) != nil || p.ValidateGrant(schemas) == nil {
		t.Fatal("deferred and strict validation must distinguish unresolved targets")
	}
	if err := p.ValidateGrant(selected); err != nil {
		t.Fatal(err)
	}
	p.Rules[0].APIGroups = []string{coreapi.Group}
	if p.ValidateGrant(selected) == nil {
		t.Fatal("accepted HTTP resource in core group")
	}
	p.Rules[0] = PermissionRule{APIGroups: []string{group}, Resources: []string{"*"}, Verbs: []string{"get"}}
	if p.ValidateGrant(selected) == nil || p.ValidateDeclaration(schemas) == nil {
		t.Fatal("wildcard expanded into an external API")
	}
}
