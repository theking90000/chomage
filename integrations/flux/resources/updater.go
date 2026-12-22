package resources

import (
	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const Updater = coreapi.UpdaterNamespace
const UpdaterInstaller = Updater + "-install"

// UpdaterEditorRole grants the updater access to Git through the editor.
// Only bootstrap may delegate the additional authority to select the platform.
func UpdaterEditorRole(platform bool) kubernetes.Object {
	type fields = kubernetes.Fields
	group := []string{editorapi.GitGroup}
	app := editorapi.GitResource(coreapi.Group, "applications")
	reads := []string{
		app, editorapi.GitResource(coreapi.Group, "registries"),
		editorapi.GitResource(updaterapi.Group, "updatepolicies"), editorapi.GitResource(coreapi.Group, "clusters"),
	}
	rules := []fields{
		{"apiGroups": group, "resources": reads, "verbs": []string{"list"}},
		{"apiGroups": group, "resources": []string{app}, "verbs": []string{"get", "patch"}},
		{"apiGroups": group, "resources": []string{app + "/pin"}, "verbs": []string{"patch"}},
	}
	if platform {
		rules = append(rules, fields{"apiGroups": group, "resources": []string{app + "/platform"}, "resourceNames": []string{coreapi.PlatformName}, "verbs": []string{"patch"}})
	}
	return kubernetes.Resource("rbac.authorization.k8s.io/v1", "Role", coreapi.DefaultSync, Updater, fields{"rules": rules})
}

func updaterResources(c instance.Config) []kubernetes.Object {
	verbs := resourceVerbs()
	type fields = kubernetes.Fields
	const group = "rbac.authorization.k8s.io"
	const api = group + "/v1"
	const apps = coreapi.DefaultWorkloads
	binding := func(space, account string) kubernetes.Object {
		return kubernetes.Resource(api, "RoleBinding", space, account, fields{
			"roleRef":  fields{"apiGroup": group, "kind": "Role", "name": account},
			"subjects": []fields{{"kind": "ServiceAccount", "name": account, "namespace": Updater}},
		})
	}
	read := []string{"get", "list", "watch"}
	local := registryReadRules(c, []fields{
		{"apiGroups": []string{coreapi.Group}, "resources": []string{"applications", "registries"}, "verbs": read},
		{"apiGroups": []string{coreapi.Group}, "resources": []string{"registries/status"}, "verbs": []string{"update"}},
		{"apiGroups": []string{updaterapi.Group}, "resources": []string{"updatepolicies"}, "verbs": read},
		{"apiGroups": []string{updaterapi.Group}, "resources": []string{"updatepolicies/status"}, "verbs": []string{"update"}},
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
		UpdaterEditorRole(c.Cluster.Updater.Platform),
		binding(coreapi.DefaultSync, Updater),
	}
}

func registryReadRules(c instance.Config, local []kubernetes.Fields) []kubernetes.Fields {
	type fields = kubernetes.Fields
	local = append(local, registryApprovalRule())
	var secrets []string
	for _, name := range c.ChartRegistries() {
		if c.Registries[name].Credential != "" {
			secrets = append(secrets, coreapi.ChartSecret(name))
		}
	}
	if len(secrets) > 0 {
		local = append(local, fields{"apiGroups": []string{""}, "resources": []string{"secrets"}, "resourceNames": secrets, "verbs": []string{"get"}})
	}
	return local
}
