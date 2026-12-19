package flux

import (
	_ "embed"
	"strings"

	"github.com/fluxcd/pkg/apis/kustomize"
	"sigs.k8s.io/yaml"

	"github.com/theking90000/chomage/integrations/kubernetes"
)

//go:embed translate.yaml
var transformations []byte

// Translation is part of the installed Flux binding, not a local renderer.
func Translation() []kustomize.Patch {
	var patches []kustomize.Patch
	if err := yaml.Unmarshal(transformations, &patches); err != nil {
		panic("invalid embedded Flux translation")
	}
	return patches
}

// Flux visits files even when their parent directory is filtered. Its
// matcher checks every path component, so explicitly allowing directories
// would also include the non-YAML files inside them.
const ignore = "*\n!*.yaml\n*.yaml/\n.*\n[Kk]ustomization.yaml\n"

// The release identity has no privileges outside its own namespace. Helm's
// release history uses Secrets. The repository reader lives in a separate
// namespace with a separate service account.
func charts(namespace, repository string, verbs []string) []kubernetes.Object {
	const name = "chomage-release"
	const group = "rbac.authorization.k8s.io"
	resource := func(api, kind string, fields kubernetes.Fields) kubernetes.Object {
		return kubernetes.Resource(api, kind, namespace, name, fields)
	}
	typ := "default"
	if strings.HasPrefix(repository, "oci://") {
		typ = "oci"
	}
	return []kubernetes.Object{
		resource("v1", "ServiceAccount", kubernetes.Fields{"automountServiceAccountToken": false}),
		resource(group+"/v1", "Role", kubernetes.Fields{"rules": []kubernetes.Fields{
			{"apiGroups": []string{""}, "resources": []string{"configmaps", "services", "secrets"}, "verbs": verbs},
			{"apiGroups": []string{"apps"}, "resources": []string{"deployments", "statefulsets", "daemonsets"}, "verbs": verbs},
			{"apiGroups": []string{"networking.k8s.io"}, "resources": []string{"networkpolicies"}, "verbs": verbs},
			{"apiGroups": []string{""}, "resources": []string{"pods", "events"}, "verbs": []string{"get", "list", "watch"}},
		}}),
		resource(group+"/v1", "RoleBinding", kubernetes.Fields{
			"roleRef":  kubernetes.Fields{"apiGroup": group, "kind": "Role", "name": name},
			"subjects": []kubernetes.Fields{{"kind": "ServiceAccount", "name": name, "namespace": namespace}},
		}),
		kubernetes.Resource("source.toolkit.fluxcd.io/v1", "HelmRepository", namespace, Binding,
			kubernetes.Fields{"spec": kubernetes.Fields{"type": typ, "url": repository, "interval": "10m0s"}}),
	}
}
