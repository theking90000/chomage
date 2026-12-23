package resources

import (
	"slices"
	"testing"

	"github.com/google/cel-go/cel"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/integrations/kubernetes"
	"go.yaml.in/yaml/v3"
)

func admissionProgram(t *testing.T, expression string) cel.Program {
	t.Helper()
	env, err := cel.NewEnv(cel.OptionalTypes(), cel.Variable("object", cel.DynType), cel.Variable("oldObject", cel.DynType), cel.Variable("params", cel.DynType), cel.Variable("variables", cel.DynType), cel.Variable("request", cel.DynType))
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
	return program
}

func TestPermissionAdmission(t *testing.T) {
	if !distribution.Includes("editor") {
		t.Skip("no Permission API in this distribution")
	}
	type fields = kubernetes.Fields
	spec := permissionAdmission()[0].Fields["spec"].(fields)
	program := admissionProgram(t, spec["validations"].([]fields)[0]["expression"].(string))
	check := func(groups, resources []string, want bool) {
		t.Helper()
		rules := []fields{{"apiGroups": groups, "resources": resources}}
		value, _, err := program.Eval(fields{"object": fields{"spec": fields{"rules": rules}}, "params": fields{"data": fields{"group.http.chomage.dev": "publisher"}}})
		if err != nil || value.Value() != want {
			t.Fatalf("admission for %v %v expected %t, got %v (%v)", groups, resources, want, value, err)
		}
	}
	for _, d := range distribution.Catalog().Kinds() {
		check([]string{d.Group}, []string{d.Resource}, true)
		check([]string{d.Group}, []string{"*"}, true)
	}
	check([]string{coreapi.Group}, editorapi.Subresources(), true)
	check([]string{editorapi.Group}, []string{"keys/ciphertext"}, false)
	check([]string{coreapi.Group}, []string{"machines", "networks"}, false)
	check([]string{coreapi.Group, networkingapi.Group}, []string{"machines"}, false)
	check([]string{"unknown.example.org"}, []string{"*"}, false)
	check([]string{"http.example.org"}, []string{"httpmessages"}, true)
	check([]string{"http.example.org"}, []string{"*"}, false)
	check([]string{"http.example.org"}, []string{"machines/status"}, false)
	check([]string{"other.chomage.dev"}, []string{"machines"}, false)
	check([]string{"http.chomage.dev"}, []string{"httpmessages"}, true)
	check([]string{"http.chomage.dev"}, []string{"*"}, false)
	check([]string{coreapi.Group}, []string{"httpmessages"}, false)
}

func TestSchemaInstaller(t *testing.T) {
	type fields = kubernetes.Fields
	var names []string
	var expression string
	for _, o := range crdResources() {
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
	files := distribution.Schemas()
	if len(files) == 0 || len(names) != len(files) {
		t.Fatal("schema files and installer grants disagree")
	}
	program := admissionProgram(t, expression)
	check := func(o kubernetes.Object, old any, want bool) {
		t.Helper()
		value, _, e := program.Eval(fields{"object": fields{"metadata": fields{"name": o.Metadata.Name}, "spec": o.Fields["spec"]}, "oldObject": old})
		if e != nil || value.Value() != want {
			t.Fatalf("admission for %s expected %t, got %v (%v)", o.Metadata.Name, want, value, e)
		}
	}
	for path, raw := range files {
		var o kubernetes.Object
		if e := yaml.Unmarshal(raw, &o); e != nil || o.Kind != "CustomResourceDefinition" || !slices.Contains(names, o.Metadata.Name) {
			t.Fatal("unapproved schema entry", path, e)
		}
		check(o, nil, true)
		prior := fields{OwnerLabel: "unrelated"}
		old := fields{"metadata": fields{"labels": prior}}
		check(o, old, false)
		prior["kustomize.toolkit.fluxcd.io/name"], prior["kustomize.toolkit.fluxcd.io/namespace"] = coreapi.CRDSource, coreapi.PlatformNamespace
		check(o, old, true)
		spec := o.Fields["spec"].(fields)
		versions := spec["versions"].([]any)
		version := versions[0].(fields)
		spec["versions"] = append(versions, fields{"name": "v2", "served": true, "storage": false})
		check(o, nil, false)
		spec["versions"] = versions
		for _, change := range []struct {
			target fields
			key    string
			value  any
		}{
			{version, "name", "unapproved"},
			{version, "served", false},
			{version, "storage", false},
			{spec, "group", "foreign.example.org"},
			{spec["names"].(fields), "kind", "Other"},
			{spec["names"].(fields), "plural", "others"},
		} {
			original := change.target[change.key]
			change.target[change.key] = change.value
			check(o, nil, false)
			change.target[change.key] = original
		}
		o.Metadata.Name = "others.chomage.dev"
		check(o, nil, false)
	}
}

func TestBundleApplyScope(t *testing.T) {
	c := config(t)
	want := map[string][]string{coreapi.OperatorNamespace: {Operator, AccessController, NetworkController}}
	if distribution.Includes("editor") {
		want[coreapi.OperatorNamespace] = append(want[coreapi.OperatorNamespace], PermissionController)
		want[Editor] = []string{Editor}
	}
	if distribution.Includes("updater") {
		want[Updater] = []string{Updater}
	}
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
		PermissionController: {"permissions"},
		NetworkController:    {"networks", "networkmembers"},
		OperatorSync:         {"kustomizations"},
		SelfUpdate:           {"ocirepositories"},
	}
	if !distribution.Includes("editor") {
		delete(reads, PermissionController)
	}
	grantReader := false
	c := platformConfig(t)
	c.Cluster.Operator.SelfUpdate = true
	for _, o := range BindingResources(c, nil, nil) {
		if o.Kind == "Role" && o.Metadata.Name == PermissionController && o.Metadata.Namespace == coreapi.DefaultSync {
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
		ns := coreapi.DefaultWorkloads
		named := ""
		switch o.Metadata.Name {
		case Operator, PermissionController, NetworkController:
			kind := map[string]string{Operator: "Application", PermissionController: "Permission", NetworkController: "Network"}[o.Metadata.Name]
			group := distribution.Group(kind)
			status := distribution.ResourceName(group, kind) + "/status"
			write := rules[1]
			if o.Metadata.Name != Operator {
				core := map[string][]string{PermissionController: {"applications"}, NetworkController: {"machines", "keys", "clusters", "clustermembers"}}
				if len(rules) != 3 || !slices.Equal(rules[1]["apiGroups"].([]string), []string{coreapi.Group}) ||
					!slices.Equal(rules[1]["resources"].([]string), core[o.Metadata.Name]) || !slices.Equal(rules[1]["verbs"].([]string), verbs) {
					t.Fatal("wrong core dependency access", o.Metadata.Name)
				}
				write = rules[2]
			}
			if !slices.Equal(rule["apiGroups"].([]string), []string{group}) || !slices.Equal(write["apiGroups"].([]string), []string{group}) ||
				!slices.Equal(write["resources"].([]string), []string{status}) || !slices.Equal(write["verbs"].([]string), []string{"update"}) {
				t.Fatal("unexpected controller scope", o.Metadata.Name)
			}
		case OperatorSync:
			ns, verbs = coreapi.DefaultSync, []string{"get"}
			if len(rules) != 2 || !slices.Equal(rule["resourceNames"].([]string), []string{Binding, coreapi.CRDSource, coreapi.PlatformSource}) ||
				!slices.Equal(rules[1]["resources"].([]string), []string{"ocirepositories"}) || !slices.Equal(rules[1]["resourceNames"].([]string), []string{coreapi.PlatformSource}) || !slices.Equal(rules[1]["verbs"].([]string), verbs) {
				t.Fatal("operator observations require exact read-only access")
			}
		case SelfUpdate:
			ns, named, verbs = coreapi.PlatformNamespace, coreapi.PlatformSource, []string{"get", "patch"}
		}
		if o.Metadata.Namespace != ns || !slices.Equal(rule["resources"].([]string), want) || !slices.Equal(rule["verbs"].([]string), verbs) ||
			named != "" && (len(rules) != 1 || !slices.Equal(rule["resourceNames"].([]string), []string{named})) {
			t.Fatal("wrong controller scope", o.Metadata.Name)
		}
		delete(reads, o.Metadata.Name)
	}
	if grantReader != distribution.Includes("editor") || len(reads) != 0 {
		t.Fatal("missing controller reads", reads)
	}
}

func TestExtensionAdmission(t *testing.T) {
	type fields = kubernetes.Fields
	program := admissionProgram(t, definitionValidation("cluster"))
	schema := func(group, app string) fields {
		return fields{
			"metadata": fields{"labels": fields{OwnerLabel: "extensions", InstanceLabel: "cluster", coreapi.ApplicationLabel: app, coreapi.ApplicationUIDLabel: "uid", "kustomize.toolkit.fluxcd.io/name": "chomage-def-web", "kustomize.toolkit.fluxcd.io/namespace": "chomage-apps"}},
			"spec":     fields{"group": group, "names": fields{"plural": "httpmessages"}, "scope": "Namespaced", "versions": []fields{{"name": "v1", "served": true, "storage": true}}},
		}
	}
	const group = "http.example.org"
	check := func(o, old fields, want bool) {
		t.Helper()
		input := fields{"object": o, "oldObject": nil}
		if old != nil {
			input["oldObject"] = old
		}
		result, _, err := program.Eval(input)
		if err != nil || result.Value() != want {
			t.Fatalf("expected %t, got %v (%v)", want, result, err)
		}
	}
	check(schema(group, "web"), nil, true)
	check(schema(group, "web"), schema(group, "web"), true)
	check(schema(group, "other"), nil, false)
	check(schema(group, "web"), schema(group, "other"), false)
	for _, domain := range []string{"test.chomage.dev", "k8s.io", "foo.kubernetes.io", "fluxcd.io", "apps"} {
		check(schema(domain, "web"), nil, false)
	}
	for key, value := range (fields{"scope": "Cluster", "conversion": fields{"strategy": "Webhook"}}) {
		o := schema(group, "web")
		o["spec"].(fields)[key] = value
		check(o, nil, false)
	}
}
