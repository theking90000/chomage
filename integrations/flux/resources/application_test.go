package resources

import (
	"slices"
	"testing"

	"github.com/google/cel-go/cel"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestProvisionerScope(t *testing.T) {
	type fields = kubernetes.Fields
	c := config(t)
	c.Registries = map[string]intent.Registry{"private": {Repository: "registry.example.org/team", Credential: "pull"}, "public": {Repository: "registry.example.org"}}
	for _, o := range provisionerResources(c, resourceVerbs()) {
		if o.Metadata.Name != Provisioner {
			continue
		}
		if o.Kind == "Role" {
			rules := o.Fields["rules"].([]fields)
			last := rules[len(rules)-1]
			if o.Metadata.Namespace != intent.DefaultWorkloads || !slices.Equal(last["resourceNames"].([]string), []string{intent.ChartSecret("private")}) || !slices.Equal(last["verbs"].([]string), []string{"get"}) {
				t.Fatal("unexpected chart credential scope")
			}
		}
		if o.Kind != "ClusterRole" {
			continue
		}
		for _, rule := range o.Fields["rules"].([]fields) {
			verbs := rule["verbs"].([]string)
			for _, r := range rule["resources"].([]string) {
				switch r {
				case "namespaces":
					if !slices.Equal(verbs, []string{"get", "create"}) {
						t.Fatal("namespace mutation")
					}
				case "clusterroles":
					if !slices.Equal(verbs, []string{"bind"}) || !slices.Equal(rule["resourceNames"].([]string), []string{ApplicationInstallerRole}) {
						t.Fatal("unrestricted installer delegation")
					}
				case "secrets":
					if !slices.Equal(verbs, []string{"create"}) && !slices.Equal(rule["resourceNames"].([]string), []string{intent.ApplicationPullSecret}) {
						t.Fatal("broad credential access")
					}
				case "rolebindings", "serviceaccounts":
				default:
					t.Fatal("unexpected provisioner resource", r)
				}
			}
		}
	}
}

// Exercise the generated CEL against both versions of a request. Missing
// fields and evaluation errors must never result in an admission.
func TestProvisionerAdmission(t *testing.T) {
	type fields = kubernetes.Fields
	const apps = "applications"
	const uid = "11111111-2222-3333-4444-555555555555"
	ns := intent.ApplicationNamespace("console")
	spec := provisionerAdmission(apps)[0].Fields["spec"].(fields)
	env, err := cel.NewEnv(cel.Variable("object", cel.DynType), cel.Variable("oldObject", cel.DynType), cel.Variable("request", cel.DynType), cel.Variable("variables", cel.DynType), cel.Variable("namespaceObject", cel.DynType))
	if err != nil {
		t.Fatal(err)
	}
	compile := func(r fields) cel.Program {
		ast, issues := env.Compile(r["expression"].(string))
		if issues.Err() != nil {
			t.Fatal(issues.Err())
		}
		p, err := env.Program(ast)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	type variable struct {
		name string
		prog cel.Program
	}
	var vars []variable
	var checks []cel.Program
	for _, r := range spec["variables"].([]fields) {
		vars = append(vars, variable{r["name"].(string), compile(r)})
	}
	for _, r := range spec["validations"].([]fields) {
		checks = append(checks, compile(r))
	}
	space := fields{"metadata": fields{"name": ns, "labels": fields{OwnerLabel: Provisioner, ApplicationLabel: "console", "pod-security.kubernetes.io/enforce": "restricted", "pod-security.kubernetes.io/audit": "restricted"}}}
	check := func(kind, operation, namespace string, old, next any, want bool) {
		t.Helper()
		values := fields{}
		input := fields{"oldObject": old, "object": next, "namespaceObject": space, "variables": values, "request": fields{"operation": operation, "kind": fields{"kind": kind}, "namespace": namespace}}
		for _, v := range vars {
			value, _, err := v.prog.Eval(input)
			if err != nil {
				t.Fatal(err)
			}
			values[v.name] = value.Value()
		}
		for _, p := range checks {
			value, _, err := p.Eval(input)
			if err != nil || value.Value() != true {
				if want {
					t.Fatalf("unexpected refusal of %s %s: %v", operation, kind, err)
				}
				return
			}
		}
		if !want {
			t.Fatalf("allowed unexpected %s %s", operation, kind)
		}
	}
	child := func(name, owner string) fields {
		return fields{"metadata": fields{"name": name, "labels": fields{OwnerLabel: owner, ApplicationLabel: "console", intent.ApplicationUIDLabel: uid}}}
	}
	check("Namespace", "CREATE", "", nil, space, true)
	check("Namespace", "DELETE", "", space, nil, false)
	labels := space["metadata"].(fields)["labels"].(fields)
	labels["chomage.dev/probe"] = "true"
	check("Namespace", "CREATE", "", nil, space, false)
	delete(labels, "chomage.dev/probe")
	installer := child(ns, Provisioner)
	installer["automountServiceAccountToken"] = false
	installer["metadata"].(fields)["labels"].(fields)["chomage.dev/ready"] = uid + "-1"
	check("ServiceAccount", "CREATE", apps, nil, installer, true)
	check("ServiceAccount", "CREATE", "sync", nil, installer, false)
	blocked := child(ns, Provisioner)
	blocked["automountServiceAccountToken"] = false
	problems := blocked["metadata"].(fields)["labels"].(fields)
	problems["chomage.dev/provisioning"] = "InstallerBindingConflict"
	check("ServiceAccount", "UPDATE", apps, installer, blocked, true)
	check("ServiceAccount", "UPDATE", apps, blocked, installer, true)
	problems["chomage.dev/ready"] = uid + "-1"
	check("ServiceAccount", "UPDATE", apps, installer, blocked, false)
	delete(problems, "chomage.dev/ready")
	problems["chomage.dev/provisioning"] = "unexpected"
	check("ServiceAccount", "UPDATE", apps, installer, blocked, false)
	runtime := child(intent.ApplicationAccount(uid), Provisioner)
	runtime["automountServiceAccountToken"] = false
	check("ServiceAccount", "CREATE", ns, nil, runtime, true)
	foreign := child(intent.ApplicationAccount(uid), "another")
	foreign["automountServiceAccountToken"] = false
	check("ServiceAccount", "UPDATE", ns, foreign, runtime, false)
	check("ServiceAccount", "DELETE", ns, foreign, nil, false)
	check("ServiceAccount", "DELETE", ns, runtime, nil, true)
	binding := child(ApplicationInstaller, Provisioner)
	binding["subjects"] = []any{fields{"kind": "ServiceAccount", "name": ns, "namespace": apps}}
	binding["roleRef"] = fields{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": ApplicationInstallerRole}
	check("RoleBinding", "CREATE", ns, nil, binding, true)
	binding["roleRef"].(fields)["name"] = "cluster-admin"
	check("RoleBinding", "CREATE", ns, nil, binding, false)
	secret := child(intent.ApplicationPullSecret, Provisioner)
	secret["data"] = fields{".dockerconfigjson": "synthetic"}
	secret["type"] = "kubernetes.io/dockerconfigjson"
	check("Secret", "CREATE", ns, nil, secret, true)
	secret["type"] = "kubernetes.io/service-account-token"
	check("Secret", "CREATE", ns, nil, secret, false)
}
