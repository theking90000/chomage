package resources

import (
	"encoding/json"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	Editor          = coreapi.EditorNamespace
	EditorInstaller = "chomage-editor-install"
	EditorTLS       = "chomage-editor-tls"
	PermissionRules = "chomage-permission-rules"
)

// Only the installer runs workloads in this namespace. The editor verifies
// audience-bound tokens and publishes its current public certificate. Client grants
// belong to separately authorized applications.
func editorResources(_ instance.Config) []kubernetes.Object {
	verbs := resourceVerbs()
	type fields = kubernetes.Fields
	const group = "rbac.authorization.k8s.io"
	const api = group + "/v1"
	subject := func(name string) []fields {
		return []fields{{"kind": "ServiceAccount", "name": name, "namespace": Editor}}
	}
	roleRef := func(kind, name string) fields {
		return fields{"apiGroup": group, "kind": kind, "name": name}
	}
	objects := []kubernetes.Object{
		kubernetes.Resource("v1", "ConfigMap", Editor, EditorTLS, nil),
		// Any authenticated workload may discover the public CA. Client
		// permissions are checked separately for every resource operation.
		kubernetes.Resource(api, "Role", Editor, EditorTLS, fields{"rules": []fields{
			{"apiGroups": []string{""}, "resources": []string{"configmaps"}, "resourceNames": []string{EditorTLS}, "verbs": []string{"get"}},
		}}),
		kubernetes.Resource(api, "RoleBinding", Editor, EditorTLS, fields{
			"roleRef":  roleRef("Role", EditorTLS),
			"subjects": []fields{{"kind": "Group", "apiGroup": group, "name": "system:serviceaccounts"}},
		}),
		kubernetes.Resource(api, "ClusterRole", "", Editor, fields{"rules": []fields{
			{"apiGroups": []string{"authorization.k8s.io"}, "resources": []string{"subjectaccessreviews"}, "verbs": []string{"create"}},
			{"apiGroups": []string{"apiextensions.k8s.io"}, "resources": []string{"customresourcedefinitions"}, "verbs": []string{"get"}},
			{"apiGroups": []string{"authentication.k8s.io"}, "resources": []string{"tokenreviews"}, "verbs": []string{"create"}},
		}}),
		kubernetes.Resource(api, "ClusterRoleBinding", "", Editor, fields{"roleRef": roleRef("ClusterRole", Editor), "subjects": subject(Editor)}),
	}
	for _, name := range []string{Editor, EditorInstaller} {
		objects = append(objects, kubernetes.Resource("v1", "ServiceAccount", Editor, name, fields{"automountServiceAccountToken": false}))
	}
	grant := func(namespace, account string, rules ...fields) {
		objects = append(objects,
			kubernetes.Resource(api, "Role", namespace, account, fields{"rules": rules}),
			kubernetes.Resource(api, "RoleBinding", namespace, account, fields{"roleRef": roleRef("Role", account), "subjects": subject(account)}))
	}
	get := []string{"get"}
	read := []string{"get", "list", "watch"}
	grant(coreapi.DefaultWorkloads, Editor, discoveryRules()...)
	grant(coreapi.DefaultSync, Editor,
		fields{"apiGroups": []string{"source.toolkit.fluxcd.io"}, "resources": []string{"gitrepositories"}, "resourceNames": []string{Binding}, "verbs": get},
		fields{"apiGroups": []string{"kustomize.toolkit.fluxcd.io"}, "resources": []string{"kustomizations"}, "resourceNames": []string{Binding}, "verbs": get})
	grant(Editor, Editor, fields{"apiGroups": []string{""}, "resources": []string{"configmaps"}, "resourceNames": []string{EditorTLS}, "verbs": []string{"get", "update"}})
	grant(Editor, EditorInstaller,
		fields{"apiGroups": []string{""}, "resources": []string{"secrets", "services"}, "verbs": verbs},
		fields{"apiGroups": []string{"apps"}, "resources": []string{"deployments"}, "verbs": verbs},
		fields{"apiGroups": []string{"networking.k8s.io"}, "resources": []string{"networkpolicies"}, "verbs": verbs},
		fields{"apiGroups": []string{"apps"}, "resources": []string{"replicasets"}, "verbs": read},
		fields{"apiGroups": []string{""}, "resources": []string{"pods", "events"}, "verbs": read})
	return objects
}

// External rules require exact names. Bootstrap verifies them against live schemas before granting access.
var publisherPermissionGroups = `
 (!r.apiGroups[0].matches(` + externalGroupPattern + `) || (` + delegatedGroup("r.apiGroups[0]") + ` && 'group.'+r.apiGroups[0] in params.data))`

func permissionAdmission() []kubernetes.Object {
	type fields = kubernetes.Fields
	const admission = "admissionregistration.k8s.io/v1"
	var permission catalog.ResourceKind
	groups := map[string][]string{}
	for _, d := range distribution.Catalog().Kinds() {
		if d.Group == editorapi.Group && d.Kind == "Permission" {
			permission = d
		}
		groups[d.Group] = append(groups[d.Group], d.Resource)
	}
	for group := range groups {
		groups[group] = append(groups[group], "*")
		if group == coreapi.Group {
			groups[group] = append(groups[group], editorapi.Subresources()...)
		}
	}

	allowed, err := json.Marshal(groups)
	if err != nil {
		panic(err)
	}
	check := `object.spec.rules.all(r, size(r.apiGroups) == 1 && size(r.resources) > 0 &&
 r.resources.all(res, res in ` + string(allowed) + `[?r.apiGroups[0]].orValue([]) ||
 (r.apiGroups[0].matches('^[a-z0-9-]+([.][a-z0-9-]+)+$') &&` + publisherPermissionGroups + ` &&
 res.matches('^[a-z]([-a-z0-9]*[a-z0-9])?$'))))`
	pair := []kubernetes.Object{
		kubernetes.Resource(admission, "ValidatingAdmissionPolicy", "", PermissionRules, fields{"spec": fields{
			"failurePolicy": "Fail",
			"matchConstraints": fields{"matchPolicy": "Exact", "objectSelector": fields{}, "namespaceSelector": fields{},
				"resourceRules": []fields{{"apiGroups": []string{permission.Group}, "apiVersions": []string{permission.Version}, "resources": []string{permission.Resource}, "operations": []string{"CREATE", "UPDATE"}, "scope": "Namespaced"}}},
			"validations": []fields{{"expression": check, "reason": "Forbidden", "message": "Permission rules must use resources in their declared API group"}},
		}}),
		kubernetes.Resource(admission, "ValidatingAdmissionPolicyBinding", "", PermissionRules, fields{"spec": fields{
			"policyName": PermissionRules, "validationActions": []string{"Deny"},
		}}),
	}
	useRegistryApprovals(pair)
	return pair
}
