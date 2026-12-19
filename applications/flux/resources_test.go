package flux

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/cel-go/cel"
	"github.com/theking90000/chomage/integrations/kubernetes"
	"go.yaml.in/yaml/v3"
)

func TestSchemaInstaller(t *testing.T) {
	type fields = kubernetes.Fields
	c := config(t)
	var names []string
	var expression string
	for _, o := range crdResources(c, nil) {
		switch o.Kind {
		case "ClusterRole":
			for _, rule := range o.Fields["rules"].([]fields) {
				verbs := rule["verbs"].([]string)
				if !slices.Equal(rule["resources"].([]string), []string{"customresourcedefinitions"}) || slices.Contains(verbs, "delete") || slices.Contains(verbs, "*") {
					t.Fatal("excessive schema permissions")
				}
				if slices.Contains(verbs, "patch") {
					names = rule["resourceNames"].([]string)
				}
			}
		case "ValidatingAdmissionPolicy":
			expression = o.Fields["spec"].(fields)["validations"].([]fields)[0]["expression"].(string)
		case "CustomResourceDefinition":
			t.Fatal("bootstrap must not install schemas directly")
		}
	}
	files, err := filepath.Glob("../chomage-crds/chart/crds/*.yaml")
	if err != nil || len(files) == 0 || len(names) != len(files) {
		t.Fatal("chart and installer grants disagree", err)
	}
	env, err := cel.NewEnv(cel.OptionalTypes(), cel.Variable("object", cel.DynType), cel.Variable("oldObject", cel.DynType))
	if err != nil {
		t.Fatal(err)
	}
	ast, issues := env.Compile(expression)
	if issues.Err() != nil {
		t.Fatal(issues.Err())
	}
	program, err := env.Program(ast)
	if err != nil {
		t.Fatal(err)
	}
	check := func(o kubernetes.Object, old any, want bool) {
		t.Helper()
		value, _, e := program.Eval(fields{"object": fields{"metadata": fields{"name": o.Metadata.Name}, "spec": o.Fields["spec"]}, "oldObject": old})
		if e != nil || value.Value() != want {
			t.Fatalf("admission for %s expected %t, got %v (%v)", o.Metadata.Name, want, value, e)
		}
	}
	for _, path := range files {
		raw, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		var o kubernetes.Object
		if e = yaml.Unmarshal(raw, &o); e != nil || o.Kind != "CustomResourceDefinition" || !slices.Contains(names, o.Metadata.Name) {
			t.Fatal("unapproved chart entry", path, e)
		}
		check(o, nil, true)
		prior := fields{OwnerLabel: Owner, InstanceLabel: c.Cluster.Trust.SystemUID}
		old := fields{"metadata": fields{"labels": prior}}
		check(o, old, true)
		prior[InstanceLabel] = "unrelated"
		check(o, old, false)
		prior["helm.toolkit.fluxcd.io/name"], prior["helm.toolkit.fluxcd.io/namespace"] = CRDs, CRDs
		check(o, old, true)
		o.Metadata.Name = "others.chomage.dev"
		check(o, nil, false)
	}
}
