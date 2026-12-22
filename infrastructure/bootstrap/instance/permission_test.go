package instance

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/distribution"
)

func TestApplicationPlacement(t *testing.T) {
	c, _ := splitFixture(t)
	for group, want := range map[string]string{
		"":                      "chomage-work-default",
		"default":               "chomage-work-default",
		"monitoring":            "chomage-work-monitoring",
		"isolated":              "chomage-app-welcome",
		"../system":             "",
		strings.Repeat("x", 49): "",
	} {
		a := c.Applications["welcome"]
		a.Namespace = group
		c.Applications["welcome"] = a
		files, err := Split(c)
		if want == "" {
			if err == nil {
				t.Fatal("accepted invalid namespace", group)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		got, err := Compile(files)
		if err != nil || got.Applications["welcome"].Namespace != group || got.Applications["welcome"].WorkloadNamespace("welcome") != want {
			t.Fatal("changed application placement", group, err)
		}
	}
}

func TestEditorPermissions(t *testing.T) {
	c, files := splitFixture(t)
	rule := editorapi.PermissionRule{APIGroups: []string{coreapi.Group}, Resources: []string{"applications/namespace"}, Verbs: []string{"create"}, ResourceNames: []string{"monitoring"}}
	if _, err := Declare(files, "Permission", "deploy", editorapi.Permission{Application: "welcome", Rules: []editorapi.PermissionRule{rule}}); err == nil {
		t.Fatal("allowed an editor grant in a shared namespace")
	}
	app := c.Applications["welcome"]
	app.Namespace = coreapi.IsolatedNamespace
	c.Applications["welcome"] = app
	files, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Permissions) != 0 {
		t.Fatal("editor access enabled without a Permission")
	}
	path, err := Lookup(files, "Application", "welcome")
	if err != nil {
		t.Fatal(err)
	}
	for name, rule := range map[string]editorapi.PermissionRule{
		"deploy":  rule,
		"network": {APIGroups: []string{networkingapi.Group}, Resources: []string{"networkmembers"}, Verbs: []string{"get", "patch"}},
		"read":    {APIGroups: []string{coreapi.Group}, Resources: []string{"*"}, Verbs: []string{"get", "list"}},
		"edit":    {APIGroups: []string{editorapi.Group}, Resources: []string{"permissions"}, Verbs: []string{"patch"}, ResourceNames: []string{"example"}},
	} {
		p := editorapi.Permission{Application: "welcome", Rules: []editorapi.PermissionRule{rule}}
		got, err := Declare(files, "Permission", name, p)
		if !distribution.Includes("editor") {
			if err == nil {
				t.Fatal("accepted a grant without an editor")
			}
			return
		}
		if err != nil || got != path {
			t.Fatal("permission should share its application stream", err)
		}
	}
	c, err = Compile(files)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Permissions) != 4 || !slices.Equal(c.ChartRegistries(), []string{"packages"}) {
		t.Fatal("permission changed chart delivery")
	}
	split, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Compile(split)
	if err != nil || !reflect.DeepEqual(got.Permissions, c.Permissions) {
		t.Fatal("permission round trip changed the effective grant", err)
	}
}

func TestRefuseInvalidPermission(t *testing.T) {
	c, _ := splitFixture(t)
	app := c.Applications["welcome"]
	app.Namespace = coreapi.IsolatedNamespace
	c.Applications["welcome"] = app
	files, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	const permission = `apiVersion: editor.chomage.dev/v1
kind: Permission
metadata: {name: grant}
spec:
  application: welcome
  rules:
    - apiGroups: [chomage.dev]
      resources: [applications]
      verbs: [patch]
`
	files["grant.yaml"] = []byte(permission)
	if !distribution.Includes("editor") {
		reject(t, files)
		return
	}
	if _, err := Compile(files); err != nil {
		t.Fatal(err)
	}
	for _, edit := range [][2]string{
		{"editor.chomage.dev/v1", "chomage.dev/v1"},
		{"welcome", "absent"},
		{"welcome", "chomage"},
		{"[chomage.dev]", "[editor.chomage.dev]"},
		{"[chomage.dev]", "[chomage.dev, networking.chomage.dev]"},
		{"[chomage.dev]", "[git.chomage.dev]"},
		{"applications", "networkmembers"},
		{"applications", "secrets"},
		{"applications", "'*'"},
		{"applications", "keys/ciphertext"},
		{"applications", "applications/*"},
		{"patch", "update"},
		{"patch", "true"},
		{"verbs: [patch]", "verbs: [patch]\n      resourceNames: []"},
		{"verbs: [patch]", "verbs: [list]\n      resourceNames: [sample]"},
		{"verbs: [patch]", "verbs: [patch]\n      resourceName: [sample]"},
	} {
		files["grant.yaml"] = []byte(strings.Replace(permission, edit[0], edit[1], 1))
		reject(t, files)
	}
}
