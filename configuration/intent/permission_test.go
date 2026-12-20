package intent

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestEditorPermissions(t *testing.T) {
	c, files := splitFixture(t)
	if len(c.Permissions) != 0 {
		t.Fatal("editor access enabled without a Permission")
	}
	path, err := files.Lookup("Application", "welcome")
	if err != nil {
		t.Fatal(err)
	}
	for name, rule := range map[string]PermissionRule{
		"read": {APIGroups: []string{EditorGroup}, Resources: []string{"*"}, Verbs: []string{"get", "list"}},
		"edit": {APIGroups: []string{EditorGroup}, Resources: []string{"permissions"}, Verbs: []string{"patch"}, ResourceNames: []string{"example"}},
	} {
		p := Permission{Application: "welcome", Rules: []PermissionRule{rule}}
		got, err := files.Declare("Permission", name, p)
		if err != nil || got != path {
			t.Fatal("permission should share its application stream", err)
		}
	}
	c, err = files.Compile()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Permissions) != 2 || !slices.Equal(c.ChartRegistries(), []string{"packages"}) {
		t.Fatal("permission changed chart delivery")
	}
	split, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	got, err := split.Compile()
	if err != nil || !reflect.DeepEqual(got.Permissions, c.Permissions) {
		t.Fatal("permission round trip changed the effective grant", err)
	}
	c.GitOps.WorkloadNamespace = ApplicationNamespace("welcome")
	if c.Validate() == nil {
		t.Fatal("ordinary workloads may not use a client namespace")
	}
}

func TestRefuseInvalidPermission(t *testing.T) {
	_, files := splitFixture(t)
	const permission = `apiVersion: chomage.dev/v1
kind: Permission
metadata: {name: grant}
spec:
  application: welcome
  rules:
    - apiGroups: [editor.chomage.dev]
      resources: [applications]
      verbs: [patch]
`
	for _, edit := range [][2]string{
		{"welcome", "absent"},
		{"welcome", "chomage"},
		{"editor.chomage.dev", "chomage.dev"},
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
