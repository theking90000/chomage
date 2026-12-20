package resources

import (
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	Operator          = intent.OperatorName
	NetworkController = "chomage-network"
	OperatorSync      = "chomage-operator-sync"
	OperatorInstaller = "chomage-operator-install"
)

// The chart owns only the two Deployments. Neither the Helm installer nor the
// runtime account can modify the bootstrap-owned roles and bindings.
func operatorResources(c intent.Config, verbs []string) []kubernetes.Object {
	type fields = kubernetes.Fields
	const ns = intent.OperatorNamespace
	const group = "rbac.authorization.k8s.io"
	apps := c.GitOps.WorkloadNamespace
	read := []string{"get", "list", "watch"}
	binding := func(space, role, account string) kubernetes.Object {
		return kubernetes.Resource(group+"/v1", "RoleBinding", space, role, fields{
			"roleRef":  fields{"apiGroup": group, "kind": "Role", "name": role},
			"subjects": []fields{{"kind": "ServiceAccount", "name": account, "namespace": ns}},
		})
	}
	return []kubernetes.Object{
		kubernetes.Resource("v1", "ServiceAccount", ns, Operator, fields{"automountServiceAccountToken": true}),
		kubernetes.Resource(group+"/v1", "Role", apps, Operator, fields{"rules": []fields{
			{"apiGroups": []string{"chomage.dev"}, "resources": []string{"applications", "clusters", "machines", "registries"}, "verbs": read},
			{"apiGroups": []string{"chomage.dev"}, "resources": []string{"applications/status"}, "verbs": []string{"update"}},
			{"apiGroups": []string{"helm.toolkit.fluxcd.io"}, "resources": []string{"helmreleases"}, "verbs": []string{"get", "list", "watch", "create", "update"}},
			{"apiGroups": []string{"helm.toolkit.fluxcd.io"}, "resources": []string{"helmreleases"}, "resourceNames": []string{intent.PlatformName}, "verbs": []string{"delete"}},
		}}),
		binding(apps, Operator, Operator),
		kubernetes.Resource(group+"/v1", "Role", c.GitOps.SyncNamespace, OperatorSync, fields{"rules": []fields{
			{"apiGroups": []string{"kustomize.toolkit.fluxcd.io"}, "resources": []string{"kustomizations"}, "resourceNames": []string{Binding}, "verbs": []string{"get"}},
		}}),
		binding(c.GitOps.SyncNamespace, OperatorSync, Operator),
		kubernetes.Resource("v1", "ServiceAccount", ns, NetworkController, fields{"automountServiceAccountToken": true}),
		kubernetes.Resource(group+"/v1", "Role", apps, NetworkController, fields{"rules": []fields{
			{"apiGroups": []string{"chomage.dev"}, "resources": []string{"networks", "networkmembers", "machines", "keys", "clusters", "clustermembers"}, "verbs": read},
			{"apiGroups": []string{"chomage.dev"}, "resources": []string{"networks/status"}, "verbs": []string{"update"}},
		}}),
		binding(apps, NetworkController, NetworkController),
		kubernetes.Resource("v1", "ServiceAccount", ns, OperatorInstaller, fields{"automountServiceAccountToken": false}),
		kubernetes.Resource(group+"/v1", "Role", ns, OperatorInstaller, fields{"rules": []fields{
			{"apiGroups": []string{""}, "resources": []string{"secrets"}, "verbs": verbs},
			{"apiGroups": []string{"apps"}, "resources": []string{"deployments"}, "verbs": verbs},
			{"apiGroups": []string{"apps"}, "resources": []string{"replicasets"}, "verbs": read},
			{"apiGroups": []string{""}, "resources": []string{"pods", "events"}, "verbs": read},
		}}),
		binding(ns, OperatorInstaller, OperatorInstaller),
	}
}
