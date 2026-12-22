package resources

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/cel-go/cel"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
	"go.yaml.in/yaml/v3"
)

func TestSchemaInstaller(t *testing.T) {
	type fields = kubernetes.Fields
	var names []string
	var expression string
	for _, o := range crdResources(CRDNames()) {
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
	files, err := filepath.Glob("../../../distribution/crds/*/*.yaml")
	if err != nil || len(files) == 0 || len(names) != len(files) {
		t.Fatal("schema files and installer grants disagree", err)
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
			t.Fatal("unapproved schema entry", path, e)
		}
		var crd struct {
			Spec struct{ Names struct{ Kind, Plural string } }
		}
		if err := yaml.Unmarshal(raw, &crd); err != nil || intent.ResourceName(crd.Spec.Names.Kind) != crd.Spec.Names.Plural || crd.Spec.Names.Plural+".chomage.dev" != o.Metadata.Name {
			t.Fatal("editor and schema resource names disagree", path)
		}
		check(o, nil, true)
		prior := fields{OwnerLabel: "unrelated"}
		old := fields{"metadata": fields{"labels": prior}}
		check(o, old, false)
		prior["kustomize.toolkit.fluxcd.io/name"], prior["kustomize.toolkit.fluxcd.io/namespace"] = intent.CRDSource, intent.PlatformNamespace
		check(o, old, true)
		o.Metadata.Name = "others.chomage.dev"
		check(o, nil, false)
	}
}

func TestBundleApplyScope(t *testing.T) {
	c := config(t)
	want := map[string][]string{intent.OperatorNamespace: {Operator, NetworkController, PermissionController}, Editor: {Editor}, Updater: {Updater}}
	for _, o := range platformResources(c) {
		if o.Kind != "Role" {
			continue
		}
		names := want[o.Metadata.Namespace]
		rules := o.Fields["rules"].([]kubernetes.Fields)
		if len(names) == 0 || len(rules) != 1 {
			t.Fatal("unexpected platform role", o.Metadata.Namespace)
		}
		for _, r := range rules {
			if !slices.Equal(r["resourceNames"].([]string), names) ||
				!slices.Equal(r["resources"].([]string), []string{"helmreleases"}) ||
				!slices.Equal(r["verbs"].([]string), []string{"get", "create", "patch", "delete"}) {
				t.Fatal("expected scoped apply and prune permissions", r)
			}
		}
		delete(want, o.Metadata.Namespace)
	}
	if len(want) != 0 {
		t.Fatal("missing installer role")
	}
}

func TestControllerReadsAndDelegation(t *testing.T) {
	reads := map[string][]string{
		Operator:             {"applications", "clusters", "machines", "registries"},
		PermissionController: {"permissions", "applications"},
		NetworkController:    {"networks", "networkmembers", "machines", "keys", "clusters", "clustermembers"},
		OperatorSync:         {"kustomizations"},
		SelfUpdate:           {"ocirepositories"},
	}
	grantReader := false
	for _, o := range slices.Concat(operatorResources(nil), statusControllers(), selfUpdateResources(true)) {
		if o.Kind == "Role" && o.Metadata.Name == PermissionController && o.Metadata.Namespace == intent.DefaultSync {
			rules := o.Fields["rules"].([]kubernetes.Fields)
			if len(rules) != 1 || !slices.Equal(rules[0]["resources"].([]string), []string{"roles", "rolebindings"}) ||
				!slices.Equal(rules[0]["verbs"].([]string), []string{"get"}) {
				t.Fatal("Permission controller may only get individual grants")
			}
			grantReader = true
			continue
		}
		want, ok := reads[o.Metadata.Name]
		if o.Kind != "Role" || !ok {
			continue
		}
		rules := o.Fields["rules"].([]kubernetes.Fields)
		rule := rules[0]
		verbs := []string{"get", "list", "watch"}
		ns := intent.DefaultWorkloads
		named := ""
		switch o.Metadata.Name {
		case Operator, PermissionController, NetworkController:
			status := map[string]string{Operator: "applications/status", PermissionController: "permissions/status", NetworkController: "networks/status"}
			if !slices.Equal(rules[1]["resources"].([]string), []string{status[o.Metadata.Name]}) ||
				!slices.Equal(rules[1]["verbs"].([]string), []string{"update"}) || o.Metadata.Name != Operator && len(rules) != 2 {
				t.Fatal("unexpected controller write access", o.Metadata.Name)
			}
		case OperatorSync:
			ns, verbs = intent.DefaultSync, []string{"get"}
			if len(rules) != 2 || !slices.Equal(rule["resourceNames"].([]string), []string{Binding, intent.CRDSource, intent.PlatformSource}) ||
				!slices.Equal(rules[1]["resources"].([]string), []string{"ocirepositories"}) || !slices.Equal(rules[1]["resourceNames"].([]string), []string{intent.PlatformSource}) || !slices.Equal(rules[1]["verbs"].([]string), verbs) {
				t.Fatal("operator observations require exact read-only access")
			}
		case SelfUpdate:
			ns, named, verbs = intent.PlatformNamespace, intent.PlatformSource, []string{"get", "patch"}
		}
		if o.Metadata.Namespace != ns || !slices.Equal(rule["resources"].([]string), want) || !slices.Equal(rule["verbs"].([]string), verbs) ||
			named != "" && (len(rules) != 1 || !slices.Equal(rule["resourceNames"].([]string), []string{named})) {
			t.Fatal("wrong controller scope", o.Metadata.Name)
		}
		delete(reads, o.Metadata.Name)
	}
	if !grantReader || len(reads) != 0 {
		t.Fatal("missing controller reads", reads)
	}
}
