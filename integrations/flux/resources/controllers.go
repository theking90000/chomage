package resources

import (
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// These controllers can report status but cannot apply Talos changes or editor grants.
func statusControllers() []kubernetes.Object {
	type fields = kubernetes.Fields
	const ns, apps = intent.OperatorNamespace, intent.DefaultWorkloads
	const group = "rbac.authorization.k8s.io"
	read := []string{"get", "list", "watch"}
	return []kubernetes.Object{
		kubernetes.Resource("v1", "ServiceAccount", ns, NetworkController, fields{"automountServiceAccountToken": true}),
		kubernetes.Resource(group+"/v1", "Role", apps, NetworkController, fields{"rules": []fields{
			{"apiGroups": []string{"chomage.dev"}, "resources": []string{"networks", "networkmembers", "machines", "keys", "clusters", "clustermembers"}, "verbs": read},
			{"apiGroups": []string{"chomage.dev"}, "resources": []string{"networks/status"}, "verbs": []string{"update"}},
		}}),
		controllerBinding(apps, NetworkController, NetworkController),

		kubernetes.Resource("v1", "ServiceAccount", ns, PermissionController, fields{"automountServiceAccountToken": true}),
		kubernetes.Resource(group+"/v1", "Role", apps, PermissionController, fields{"rules": []fields{
			{"apiGroups": []string{"chomage.dev"}, "resources": []string{"permissions", "applications"}, "verbs": read},
			{"apiGroups": []string{"chomage.dev"}, "resources": []string{"permissions/status"}, "verbs": []string{"update"}},
		}}),
		controllerBinding(apps, PermissionController, PermissionController),
		kubernetes.Resource(group+"/v1", "Role", intent.DefaultSync, PermissionController, fields{"rules": []fields{
			{"apiGroups": []string{group}, "resources": []string{"roles", "rolebindings"}, "verbs": []string{"get"}},
		}}),
		controllerBinding(intent.DefaultSync, PermissionController, PermissionController),
	}
}
