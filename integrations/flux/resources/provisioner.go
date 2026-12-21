package resources

import (
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	Provisioner              = intent.Provisioner
	ApplicationInstaller     = intent.ApplicationInstaller
	ApplicationInstallerRole = intent.ApplicationInstallerRole
	ApplicationLabel         = intent.ApplicationLabel
)

// The provisioner can bind this role inside an application namespace but
// cannot change its rules. Neither runtime nor installer receives RBAC writes.
func installerRole(verbs []string) kubernetes.Object {
	type fields = kubernetes.Fields
	return kubernetes.Resource("rbac.authorization.k8s.io/v1", "ClusterRole", "", ApplicationInstallerRole, fields{"rules": []fields{
		{"apiGroups": []string{""}, "resources": []string{"configmaps", "services", "secrets"}, "verbs": verbs},
		{"apiGroups": []string{"apps"}, "resources": []string{"deployments", "statefulsets", "daemonsets"}, "verbs": verbs},
		{"apiGroups": []string{"networking.k8s.io"}, "resources": []string{"networkpolicies"}, "verbs": verbs},
		{"apiGroups": []string{""}, "resources": []string{"pods", "events"}, "verbs": []string{"get", "list", "watch"}},
	}})
}

func provisionerResources(c intent.Config, verbs []string) []kubernetes.Object {
	type fields = kubernetes.Fields
	const group = "rbac.authorization.k8s.io"
	const api = group + "/v1"
	const ns = intent.OperatorNamespace
	const apps = intent.DefaultWorkloads
	binding := func(kind string) fields {
		return fields{
			"roleRef":  fields{"apiGroup": group, "kind": kind, "name": Provisioner},
			"subjects": []fields{{"kind": "ServiceAccount", "name": Provisioner, "namespace": ns}},
		}
	}
	local := []fields{
		{"apiGroups": []string{"chomage.dev"}, "resources": []string{"applications", "registries"}, "verbs": []string{"get", "list", "watch"}},
		{"apiGroups": []string{"chomage.dev"}, "resources": []string{"registries/status"}, "verbs": []string{"update"}},
		{"apiGroups": []string{"helm.toolkit.fluxcd.io"}, "resources": []string{"helmreleases"}, "verbs": []string{"get"}},
		{"apiGroups": []string{""}, "resources": []string{"serviceaccounts"}, "verbs": []string{"list", "watch"}},
	}
	// RBAC cannot limit CREATE by name. Admission enforces the name,
	// namespace and exact object shape for every allowed mutation.
	rules := []fields{
		{"apiGroups": []string{""}, "resources": []string{"namespaces"}, "verbs": []string{"get", "create"}},
		{"apiGroups": []string{""}, "resources": []string{"serviceaccounts"}, "verbs": []string{"get", "create", "update", "delete"}},
		{"apiGroups": []string{""}, "resources": []string{"secrets"}, "verbs": []string{"create"}},
		{"apiGroups": []string{""}, "resources": []string{"secrets"}, "resourceNames": []string{intent.ApplicationPullSecret}, "verbs": []string{"get", "update", "delete"}},
		{"apiGroups": []string{group}, "resources": []string{"rolebindings"}, "verbs": []string{"create"}},
		{"apiGroups": []string{group}, "resources": []string{"rolebindings"}, "resourceNames": []string{ApplicationInstaller}, "verbs": []string{"get", "delete"}},
		{"apiGroups": []string{group}, "resources": []string{"clusterroles"}, "resourceNames": []string{ApplicationInstallerRole}, "verbs": []string{"bind"}},
	}
	return append(provisionerAdmission(apps),
		installerRole(verbs),
		kubernetes.Resource("v1", "ServiceAccount", ns, Provisioner, fields{"automountServiceAccountToken": true}),
		kubernetes.Resource(api, "ClusterRole", "", Provisioner, fields{"rules": rules}),
		kubernetes.Resource(api, "ClusterRoleBinding", "", Provisioner, binding("ClusterRole")),
		kubernetes.Resource(api, "Role", apps, Provisioner, fields{"rules": registryReadRules(c, local)}),
		kubernetes.Resource(api, "RoleBinding", apps, Provisioner, binding("Role")))
}

func registryReadRules(c intent.Config, local []kubernetes.Fields) []kubernetes.Fields {
	type fields = kubernetes.Fields
	local = append(local, registryApprovalRule())
	var secrets []string
	for _, name := range c.ChartRegistries() {
		if c.Registries[name].Credential != "" {
			secrets = append(secrets, intent.ChartSecret(name))
		}
	}
	if len(secrets) > 0 {
		local = append(local, fields{"apiGroups": []string{""}, "resources": []string{"secrets"}, "resourceNames": secrets, "verbs": []string{"get"}})
	}
	return local
}

func registryApprovalRule() kubernetes.Fields {
	return kubernetes.Fields{"apiGroups": []string{""}, "resources": []string{"configmaps"}, "resourceNames": []string{intent.RegistryApprovals}, "verbs": []string{"get"}}
}
