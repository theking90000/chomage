package resources

import (
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	Editor          = intent.EditorNamespace
	EditorInstaller = "chomage-editor-install"
	EditorClient    = "chomage-editor-client"
	EditorTLS       = "chomage-editor-tls"
)

// Only the installer runs workloads in this namespace. The editor verifies
// audience-bound tokens and publishes its current public certificate. The
// client receives editor permissions only, never Git credentials.
func editorResources(syncNS string, verbs []string) []kubernetes.Object {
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
		kubernetes.Resource(api, "ClusterRole", "", Editor, fields{"rules": []fields{
			{"apiGroups": []string{"authorization.k8s.io"}, "resources": []string{"subjectaccessreviews"}, "verbs": []string{"create"}},
			{"apiGroups": []string{"authentication.k8s.io"}, "resources": []string{"tokenreviews"}, "verbs": []string{"create"}},
		}}),
		kubernetes.Resource(api, "ClusterRoleBinding", "", Editor, fields{"roleRef": roleRef("ClusterRole", Editor), "subjects": subject(Editor)}),
	}
	for _, name := range []string{Editor, EditorInstaller, EditorClient} {
		objects = append(objects, kubernetes.Resource("v1", "ServiceAccount", Editor, name, fields{"automountServiceAccountToken": false}))
	}
	grant := func(namespace, account string, rules ...fields) {
		objects = append(objects,
			kubernetes.Resource(api, "Role", namespace, account, fields{"rules": rules}),
			kubernetes.Resource(api, "RoleBinding", namespace, account, fields{"roleRef": roleRef("Role", account), "subjects": subject(account)}))
	}
	get := []string{"get"}
	read := []string{"get", "list", "watch"}
	grant(syncNS, Editor,
		fields{"apiGroups": []string{"source.toolkit.fluxcd.io"}, "resources": []string{"gitrepositories"}, "resourceNames": []string{Binding}, "verbs": get},
		fields{"apiGroups": []string{"kustomize.toolkit.fluxcd.io"}, "resources": []string{"kustomizations"}, "resourceNames": []string{Binding}, "verbs": get})
	grant(Editor, Editor, fields{"apiGroups": []string{""}, "resources": []string{"configmaps"}, "resourceNames": []string{EditorTLS}, "verbs": []string{"get", "update"}})
	var readable []string
	for _, d := range intent.ResourceKinds() {
		readable = append(readable, d.Resource)
	}
	grant(Editor, EditorClient,
		fields{"apiGroups": []string{""}, "resources": []string{"configmaps"}, "resourceNames": []string{EditorTLS}, "verbs": get},
		fields{"apiGroups": []string{intent.EditorGroup}, "resources": readable, "verbs": []string{"get", "list"}},
		fields{"apiGroups": []string{intent.EditorGroup}, "resources": []string{"applications", "machines", "networks", "networkmembers", "clustermembers", "clusteraccesses", "registries"}, "verbs": []string{"create", "patch", "delete"}})
	grant(Editor, EditorInstaller,
		fields{"apiGroups": []string{""}, "resources": []string{"secrets", "services"}, "verbs": verbs},
		fields{"apiGroups": []string{"apps"}, "resources": []string{"deployments"}, "verbs": verbs},
		fields{"apiGroups": []string{"networking.k8s.io"}, "resources": []string{"networkpolicies"}, "verbs": verbs},
		fields{"apiGroups": []string{"apps"}, "resources": []string{"replicasets"}, "verbs": read},
		fields{"apiGroups": []string{""}, "resources": []string{"pods", "events"}, "verbs": read})
	return objects
}
