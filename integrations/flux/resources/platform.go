package resources

import (
	"slices"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

type PlatformDeployment struct {
	Name, Account, Mode string
}

type PlatformComponent struct {
	Namespace, Name, Installer, Chart string
	Deployments                       []PlatformDeployment
}

// Bootstrap authorizes this inventory. A bundle cannot select its own installers.
func PlatformComponents() []PlatformComponent {
	return []PlatformComponent{
		{intent.OperatorNamespace, Operator, OperatorInstaller, intent.OperatorPackage, []PlatformDeployment{
			{Operator, Operator, "application"},
			{Operator + "-network", NetworkController, "network"},
			{Operator + "-provision", Provisioner, "provision"},
		}},
		{Editor, Editor, EditorInstaller, "editor", []PlatformDeployment{{Editor, Editor, ""}}},
	}
}

// ValidRelease applies the same installer and placement constraints to a
// candidate bundle and the live Flux release. Omitted namespaces are local.
func (c PlatformComponent) ValidRelease(spec map[string]any) bool {
	if spec["releaseName"] != c.Name || spec["serviceAccountName"] != c.Installer || spec["kubeConfig"] != nil {
		return false
	}
	for _, key := range []string{"targetNamespace", "storageNamespace"} {
		if ns, set := spec[key]; set && ns != c.Namespace {
			return false
		}
	}
	for _, key := range []string{"install", "upgrade"} {
		policy, _ := spec[key].(map[string]any)
		if policy["crds"] != "Skip" {
			return false
		}
	}
	ref, _ := spec["chartRef"].(map[string]any)
	ns, present := ref["namespace"]
	return ref["kind"] == "OCIRepository" && ref["name"] == c.Name && (!present || ns == c.Namespace)
}

// PlatformNamespaces returns each workload namespace once, in release order.
func PlatformNamespaces() []string {
	var names []string
	for _, c := range PlatformComponents() {
		if !slices.Contains(names, c.Namespace) {
			names = append(names, c.Namespace)
		}
	}
	return names
}

// Flux owns the bundle contents. Bootstrap grants its reconciler access only
// to the chart sources and releases, never to its own source or RBAC.
func platformResources(c intent.Config) []kubernetes.Object {
	type fields = kubernetes.Fields
	const ns, name = intent.PlatformNamespace, intent.PlatformSource
	const rbac = "rbac.authorization.k8s.io/v1"
	objects := []kubernetes.Object{kubernetes.Resource("v1", "ServiceAccount", ns, name, fields{"automountServiceAccountToken": false})}
	for _, space := range PlatformNamespaces() {
		var names []string
		for _, target := range PlatformComponents() {
			if target.Namespace == space {
				names = append(names, target.Name)
			}
		}
		// A named apply PATCH also checks create on that name when absent.
		rules := []fields{}
		for _, r := range []struct{ group, kind string }{{"source.toolkit.fluxcd.io", "ocirepositories"}, {"helm.toolkit.fluxcd.io", "helmreleases"}} {
			rules = append(rules, fields{"apiGroups": []string{r.group}, "resources": []string{r.kind}, "resourceNames": names, "verbs": []string{"get", "create", "patch", "delete"}})
		}
		objects = append(objects,
			kubernetes.Resource(rbac, "Role", space, name, fields{"rules": rules}),
			kubernetes.Resource(rbac, "RoleBinding", space, name, fields{
				"roleRef":  fields{"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": name},
				"subjects": []fields{{"kind": "ServiceAccount", "name": name, "namespace": ns}},
			}))
	}
	registry := c.PullRegistry()
	path, _ := c.PackagePath(c.Applications[intent.PlatformName].Package)
	source := fields{"interval": "10m", "url": "oci://" + path,
		"ref": fields{"digest": c.Applications[intent.PlatformName].Digest}}
	schemas := fields{
		"interval": "1m", "timeout": "5m", "path": "./crds", "prune": false, "wait": true, "deletionPolicy": "Orphan",
		"sourceRef": fields{"kind": "OCIRepository", "name": name}, "serviceAccountName": CRDInstaller,
	}
	sync := fields{
		"dependsOn": []fields{{"name": intent.CRDSource}},
		"interval":  "1m", "timeout": "5m", "path": "./components", "prune": true, "wait": true, "deletionPolicy": "Orphan",
		"sourceRef": fields{"kind": "OCIRepository", "name": name}, "serviceAccountName": name,
		"postBuild": fields{"substitute": fields{"registry": registry.Repository, "workloadNamespace": intent.DefaultWorkloads, "binding": intent.DefaultSync + "/" + Binding}},
	}
	if registry.Credential != "" {
		source["secretRef"] = fields{"name": RegistrySecret}
		sync["patches"] = []fields{
			{"target": fields{"kind": "OCIRepository"}, "patch": `[{"op":"add","path":"/spec/secretRef","value":{"name":"` + RegistrySecret + `"}}]`},
			{"target": fields{"kind": "HelmRelease"}, "patch": `[{"op":"add","path":"/spec/values/image/pullSecrets","value":["` + RegistrySecret + `"]}]`},
		}
	}
	return append(objects,
		kubernetes.Resource("source.toolkit.fluxcd.io/v1", "OCIRepository", ns, name, fields{"spec": source}),
		kubernetes.Resource("kustomize.toolkit.fluxcd.io/v1", "Kustomization", ns, intent.CRDSource, fields{"spec": schemas}),
		kubernetes.Resource("kustomize.toolkit.fluxcd.io/v1", "Kustomization", ns, name, fields{"spec": sync}))
}
