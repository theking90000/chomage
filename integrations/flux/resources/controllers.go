package resources

import (
	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	NetworkController    = "chomage-network"
	PermissionController = "chomage-permission"
)

// These controllers can report status but cannot apply Talos changes or editor grants.
func networkResources(_ instance.Config) []kubernetes.Object {
	type fields = kubernetes.Fields
	const ns, apps = coreapi.OperatorNamespace, coreapi.DefaultWorkloads
	const group = "rbac.authorization.k8s.io"
	read := []string{"get", "list", "watch"}
	return []kubernetes.Object{
		kubernetes.Resource("v1", "ServiceAccount", ns, NetworkController, fields{"automountServiceAccountToken": true}),
		kubernetes.Resource(group+"/v1", "Role", apps, NetworkController, fields{"rules": []fields{
			{"apiGroups": []string{networkingapi.Group}, "resources": []string{"networks", "networkmembers"}, "verbs": read},
			{"apiGroups": []string{coreapi.Group}, "resources": []string{"machines", "keys", "clusters", "clustermembers"}, "verbs": read},
			{"apiGroups": []string{networkingapi.Group}, "resources": []string{"networks/status"}, "verbs": []string{"update"}},
		}}),
		controllerBinding(apps, NetworkController, NetworkController),
	}
}

func permissionResources(_ instance.Config) []kubernetes.Object {
	type fields = kubernetes.Fields
	const ns, apps = coreapi.OperatorNamespace, coreapi.DefaultWorkloads
	const group = "rbac.authorization.k8s.io"
	read := []string{"get", "list", "watch"}
	return append(permissionAdmission(),
		kubernetes.Resource("v1", "ServiceAccount", ns, PermissionController, fields{"automountServiceAccountToken": true}),
		kubernetes.Resource(group+"/v1", "Role", apps, PermissionController, fields{"rules": []fields{
			{"apiGroups": []string{editorapi.Group}, "resources": []string{"permissions"}, "verbs": read},
			{"apiGroups": []string{coreapi.Group}, "resources": []string{"applications"}, "verbs": read},
			{"apiGroups": []string{editorapi.Group}, "resources": []string{"permissions/status"}, "verbs": []string{"update"}},
		}}),
		controllerBinding(apps, PermissionController, PermissionController),
		kubernetes.Resource(group+"/v1", "Role", coreapi.DefaultSync, PermissionController, fields{"rules": []fields{
			{"apiGroups": []string{group}, "resources": []string{"roles", "rolebindings"}, "verbs": []string{"get"}},
		}}),
		controllerBinding(coreapi.DefaultSync, PermissionController, PermissionController),
	)
}
