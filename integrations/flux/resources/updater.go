package resources

import (
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const Updater = intent.UpdaterNamespace
const UpdaterInstaller = Updater + "-install"

// The updater edits Applications through the editor. Its live Kubernetes
// writes are restricted to Registry and UpdatePolicy status. Only bootstrap can delegate
// the additional authority to select the platform itself.
func updaterEditorRole(platform bool) kubernetes.Object {
	type fields = kubernetes.Fields
	group := []string{editorapi.EditorGroup}
	rules := []fields{
		{"apiGroups": group, "resources": []string{"applications", "registries", "updatepolicies", "clusters"}, "verbs": []string{"list"}},
		{"apiGroups": group, "resources": []string{"applications"}, "verbs": []string{"get", "patch"}},
		{"apiGroups": group, "resources": []string{"applications/pin"}, "verbs": []string{"patch"}},
	}
	if platform {
		rules = append(rules, fields{"apiGroups": group, "resources": []string{"applications/platform"}, "resourceNames": []string{intent.PlatformName}, "verbs": []string{"patch"}})
	}
	return kubernetes.Resource("rbac.authorization.k8s.io/v1", "Role", intent.DefaultSync, Updater, fields{"rules": rules})
}

func updaterResources(c intent.Config, verbs []string) []kubernetes.Object {
	type fields = kubernetes.Fields
	const group = "rbac.authorization.k8s.io"
	const api = group + "/v1"
	const apps = intent.DefaultWorkloads
	binding := func(space, account string) kubernetes.Object {
		return kubernetes.Resource(api, "RoleBinding", space, account, fields{
			"roleRef":  fields{"apiGroup": group, "kind": "Role", "name": account},
			"subjects": []fields{{"kind": "ServiceAccount", "name": account, "namespace": Updater}},
		})
	}
	read := []string{"get", "list", "watch"}
	local := registryReadRules(c, []fields{
		{"apiGroups": []string{"chomage.dev"}, "resources": []string{"applications", "registries", "updatepolicies"}, "verbs": read},
		{"apiGroups": []string{"chomage.dev"}, "resources": []string{"registries/status"}, "verbs": []string{"update"}},
		{"apiGroups": []string{"chomage.dev"}, "resources": []string{"updatepolicies/status"}, "verbs": []string{"update"}},
	})
	return []kubernetes.Object{
		kubernetes.Resource("v1", "ServiceAccount", Updater, Updater, fields{"automountServiceAccountToken": true}),
		kubernetes.Resource("v1", "ServiceAccount", Updater, UpdaterInstaller, fields{"automountServiceAccountToken": false}),
		kubernetes.Resource(api, "Role", Updater, UpdaterInstaller, fields{"rules": []fields{
			{"apiGroups": []string{""}, "resources": []string{"secrets"}, "verbs": verbs},
			{"apiGroups": []string{"apps"}, "resources": []string{"deployments"}, "verbs": verbs},
			{"apiGroups": []string{"apps"}, "resources": []string{"replicasets"}, "verbs": read},
			{"apiGroups": []string{""}, "resources": []string{"pods", "events"}, "verbs": read},
		}}),
		binding(Updater, UpdaterInstaller),
		kubernetes.Resource(api, "Role", apps, Updater, fields{"rules": local}),
		binding(apps, Updater),
		updaterEditorRole(c.Cluster.Updater.Platform),
		binding(intent.DefaultSync, Updater),
	}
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
