package resources

import (
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const AccessController = "chomage-access"

// Each component has one Deployment and runtime account named after its release.
type PlatformComponent struct {
	Namespace, Name, Installer, Chart, Image string
}

// The distribution selects components. Only bootstrap can authorize a
// component's installer, placement and grants. None come from the OCI bundle.
var componentPolicies = map[string]struct {
	namespace, name, installer, chart string
	resources                         func(instance.Config) []kubernetes.Object
}{
	"operator":   {coreapi.OperatorNamespace, Operator, OperatorInstaller, coreapi.OperatorPackage, operatorResources},
	"access":     {coreapi.OperatorNamespace, AccessController, OperatorInstaller, coreapi.OperatorPackage, accessResources},
	"network":    {coreapi.OperatorNamespace, NetworkController, OperatorInstaller, coreapi.OperatorPackage, networkResources},
	"permission": {coreapi.OperatorNamespace, PermissionController, OperatorInstaller, coreapi.OperatorPackage, permissionResources},
	"editor":     {Editor, Editor, EditorInstaller, "editor", editorResources},
	"updater":    {Updater, Updater, UpdaterInstaller, "updater", updaterResources},
}

func PlatformComponents() []PlatformComponent {
	var components []PlatformComponent
	for _, component := range distribution.Components() {
		image := component.Image
		p, ok := componentPolicies[image]
		if !ok {
			panic("missing bootstrap policy for " + image)
		}
		components = append(components, PlatformComponent{p.namespace, p.name, p.installer, p.chart, image})
	}
	return components
}

// ValidRelease applies the same installer and placement constraints to a
// candidate bundle and the live Flux release. Omitted namespaces are local.
func (c PlatformComponent) ValidRelease(spec map[string]any, registry coreapi.Registry) bool {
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
	values, _ := spec["values"].(map[string]any)
	image, _ := values["image"].(map[string]any)
	imageDigest, _ := image["digest"].(string)
	if image["repository"] != registry.Repository+"/images/"+c.Image || !coreapi.Digest(imageDigest) {
		return false
	}
	chart, _ := spec["chart"].(map[string]any)
	src, _ := chart["spec"].(map[string]any)
	// Only bootstrap adds a pull secret. The bundle must leave the Helm
	// layer selection and registry authentication to Flux and bootstrap.
	for key := range src {
		switch key {
		case "url", "ref", "suspend", "secretRef":
		default:
			return false
		}
	}
	secret, _ := src["secretRef"].(map[string]any)
	if registry.Credential == "" && src["secretRef"] != nil ||
		registry.Credential != "" && secret["name"] != RegistrySecret {
		return false
	}
	ref, _ := src["ref"].(map[string]any)
	digest, _ := ref["digest"].(string)
	return spec["chartRef"] == nil && chart["kind"] == "OCIRepository" &&
		src["url"] == "oci://"+registry.Repository+"/charts/"+c.Chart && (src["suspend"] == nil || src["suspend"] == false) &&
		len(ref) == 1 && coreapi.Digest(digest)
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

func platformRole(space string, names []string) kubernetes.Object {
	type fields = kubernetes.Fields
	// A named apply PATCH also checks create on that name when absent.
	rules := []fields{{
		"apiGroups": []string{"helm.toolkit.fluxcd.io"}, "resources": []string{"helmreleases"},
		"resourceNames": names, "verbs": []string{"get", "create", "patch", "delete"},
	}}
	return kubernetes.Resource("rbac.authorization.k8s.io/v1", "Role", space, coreapi.PlatformSource, fields{"rules": rules})
}

// Flux owns the bundle contents. Bootstrap grants its reconciler access only
// to the component releases, never to its own source or RBAC.
func platformResources(c instance.Config) []kubernetes.Object {
	type fields = kubernetes.Fields
	const ns, name = coreapi.PlatformNamespace, coreapi.PlatformSource
	const rbac = "rbac.authorization.k8s.io/v1"
	objects := []kubernetes.Object{kubernetes.Resource("v1", "ServiceAccount", ns, name, fields{"automountServiceAccountToken": false})}
	for _, space := range PlatformNamespaces() {
		var names []string
		for _, target := range PlatformComponents() {
			if target.Namespace == space {
				names = append(names, target.Name)
			}
		}
		objects = append(objects,
			platformRole(space, names),
			kubernetes.Resource(rbac, "RoleBinding", space, name, fields{
				"roleRef":  fields{"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": name},
				"subjects": []fields{{"kind": "ServiceAccount", "name": name, "namespace": ns}},
			}))
	}
	registry := c.PullRegistry()
	path, _ := c.PackagePath(c.Applications[coreapi.PlatformName].Package)
	source := fields{"interval": "10m", "url": "oci://" + path,
		"ref": fields{"digest": c.Applications[coreapi.PlatformName].Digest}}
	schemas := fields{
		"interval": "1m", "timeout": "5m", "path": "./crds", "prune": false, "wait": true, "deletionPolicy": "Orphan",
		"sourceRef": fields{"kind": "OCIRepository", "name": name}, "serviceAccountName": CRDInstaller,
	}
	substitutions := fields{"registry": registry.Repository, "workloadNamespace": coreapi.DefaultWorkloads}
	if distribution.Includes("editor") {
		substitutions["binding"] = coreapi.DefaultSync + "/" + Binding
	}
	sync := fields{
		"dependsOn": []fields{{"name": coreapi.CRDSource}},
		"interval":  "1m", "timeout": "5m", "path": "./components", "prune": true, "wait": true, "deletionPolicy": "Orphan",
		"sourceRef": fields{"kind": "OCIRepository", "name": name}, "serviceAccountName": name,
		"postBuild": fields{"substitute": substitutions},
	}
	if registry.Credential != "" {
		source["secretRef"] = fields{"name": RegistrySecret}
		sync["patches"] = []fields{{
			"target": fields{"kind": "HelmRelease"},
			"patch":  `[{"op":"add","path":"/spec/chart/spec/secretRef","value":{"name":"` + RegistrySecret + `"}},{"op":"add","path":"/spec/values/image/pullSecrets","value":["` + RegistrySecret + `"]}]`,
		}}
	}
	return append(objects,
		kubernetes.Resource("source.toolkit.fluxcd.io/v1", "OCIRepository", ns, name, fields{"spec": source}),
		kubernetes.Resource("kustomize.toolkit.fluxcd.io/v1", "Kustomization", ns, coreapi.CRDSource, fields{"spec": schemas}),
		kubernetes.Resource("kustomize.toolkit.fluxcd.io/v1", "Kustomization", ns, name, fields{"spec": sync}))
}
