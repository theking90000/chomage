package resources

import (
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Flux visits files even when their parent directory is filtered. Its
// matcher checks every path component, so explicitly allowing directories
// would also include the non-YAML files inside them.
const ignore = "*\n!*.yaml\n*.yaml/\n.*\n[Kk]ustomization.yaml\n"

func chartRepository(namespace, name, repository, secret string) kubernetes.Object {
	typ := "default"
	if strings.HasPrefix(repository, "oci://") {
		typ = "oci"
	}
	source := kubernetes.Fields{"type": typ, "url": repository, "interval": "10m0s"}
	if secret != "" {
		source["secretRef"] = kubernetes.Fields{"name": secret}
	}
	return kubernetes.Resource("source.toolkit.fluxcd.io/v1", "HelmRepository", namespace, name, kubernetes.Fields{"spec": source})
}

const (
	ApplicationInstaller = "chomage-release"
	ApplicationLabel     = "chomage.dev/application"
)

// ApplicationResources separates the Helm impersonation identity in the
// declaration namespace from the runtime identity in the application's own
// namespace. Only the latter namespace grants installer permissions.
func ApplicationResources(c intent.Config, name string, auth []byte) []kubernetes.Object {
	type fields = kubernetes.Fields
	const group = "rbac.authorization.k8s.io"
	const api = group + "/v1"
	target := intent.ApplicationNamespace(name)
	source := c.GitOps.WorkloadNamespace
	space := namespace(target)
	space.Metadata.Labels[ApplicationLabel] = name
	objects := []kubernetes.Object{space}
	runtime := fields{"automountServiceAccountToken": false}
	if c.Registries[c.Applications[name].Package.Registry].Credential != "" {
		objects = append(objects, PullSecret(target, auth))
		runtime["imagePullSecrets"] = []fields{{"name": RegistrySecret}}
	}
	verbs := resourceVerbs()
	objects = append(objects,
		kubernetes.Resource("v1", "ServiceAccount", target, intent.ApplicationAccount, runtime),
		kubernetes.Resource("v1", "ServiceAccount", source, target, fields{"automountServiceAccountToken": false}),
		kubernetes.Resource(api, "Role", target, ApplicationInstaller, fields{"rules": []fields{
			{"apiGroups": []string{""}, "resources": []string{"configmaps", "services", "secrets"}, "verbs": verbs},
			{"apiGroups": []string{"apps"}, "resources": []string{"deployments", "statefulsets", "daemonsets"}, "verbs": verbs},
			{"apiGroups": []string{"networking.k8s.io"}, "resources": []string{"networkpolicies"}, "verbs": verbs},
			{"apiGroups": []string{""}, "resources": []string{"pods", "events"}, "verbs": []string{"get", "list", "watch"}},
		}}),
		kubernetes.Resource(api, "RoleBinding", target, ApplicationInstaller, fields{
			"roleRef":  fields{"apiGroup": group, "kind": "Role", "name": ApplicationInstaller},
			"subjects": []fields{{"kind": "ServiceAccount", "name": target, "namespace": source}},
		}))
	return Owned(c, objects)
}
