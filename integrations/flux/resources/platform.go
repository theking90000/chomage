package resources

import (
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

type PlatformComponent struct {
	Namespace, Name, Installer, Chart string
}

// PlatformComponents defines the release boundaries checked during discovery,
// granted by bootstrap and verified against the live bundle.
func PlatformComponents() []PlatformComponent {
	return []PlatformComponent{
		{CRDs, CRDs, CRDInstaller, CRDs},
		{intent.OperatorNamespace, Operator, OperatorInstaller, intent.OperatorPackage},
		{Editor, Editor, EditorInstaller, "editor"},
	}
}

// Flux owns the bundle contents. Bootstrap grants its reconciler access only
// to the chart sources and releases, never to its own source or RBAC.
func platformResources(c intent.Config) []kubernetes.Object {
	type fields = kubernetes.Fields
	const ns, name = intent.OperatorNamespace, intent.PlatformSource
	const rbac = "rbac.authorization.k8s.io/v1"
	objects := []kubernetes.Object{kubernetes.Resource("v1", "ServiceAccount", ns, name, fields{"automountServiceAccountToken": false})}
	for _, target := range PlatformComponents() {
		// A named apply PATCH also checks create on that name when absent.
		rules := []fields{}
		for _, r := range []struct{ group, kind string }{{"source.toolkit.fluxcd.io", "ocirepositories"}, {"helm.toolkit.fluxcd.io", "helmreleases"}} {
			rules = append(rules, fields{"apiGroups": []string{r.group}, "resources": []string{r.kind}, "resourceNames": []string{target.Name}, "verbs": []string{"get", "create", "patch", "delete"}})
		}
		objects = append(objects,
			kubernetes.Resource(rbac, "Role", target.Namespace, name, fields{"rules": rules}),
			kubernetes.Resource(rbac, "RoleBinding", target.Namespace, name, fields{
				"roleRef":  fields{"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": name},
				"subjects": []fields{{"kind": "ServiceAccount", "name": name, "namespace": ns}},
			}))
	}
	registry := c.PullRegistry()
	path, _ := c.PackagePath(c.Applications[intent.PlatformName].Package)
	source := fields{"interval": "10m", "url": "oci://" + path,
		"ref": fields{"digest": c.Applications[intent.PlatformName].Digest}}
	sync := fields{
		"interval": "1m", "timeout": "5m", "path": "./", "prune": true, "wait": true, "deletionPolicy": "Orphan",
		"sourceRef": fields{"kind": "OCIRepository", "name": name}, "serviceAccountName": name,
		"postBuild": fields{"substitute": fields{"registry": registry.Repository, "workloadNamespace": c.GitOps.WorkloadNamespace, "binding": c.GitOps.SyncNamespace + "/" + Binding}},
	}
	if registry.Credential != "" {
		source["secretRef"] = fields{"name": RegistrySecret}
		sync["patches"] = []fields{
			{"target": fields{"kind": "OCIRepository"}, "patch": `[{"op":"add","path":"/spec/secretRef","value":{"name":"` + RegistrySecret + `"}}]`},
			{"target": fields{"kind": "HelmRelease", "name": Operator + "|" + Editor}, "patch": `[{"op":"add","path":"/spec/values/image/pullSecrets","value":["` + RegistrySecret + `"]}]`},
		}
	}
	return append(objects,
		kubernetes.Resource("source.toolkit.fluxcd.io/v1", "OCIRepository", ns, name, fields{"spec": source}),
		kubernetes.Resource("kustomize.toolkit.fluxcd.io/v1", "Kustomization", ns, name, fields{"spec": sync}))
}
