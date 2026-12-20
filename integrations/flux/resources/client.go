package resources

import (
	"fmt"

	"github.com/fluxcd/pkg/apis/kustomize"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const ClientAccount = "chomage-client"

// ClientResources puts each authorized chart in a separate workload boundary.
// The editor grant comes last so it can also be revoked first. Without a grant
// the result is an inventory for withdrawal only, including any pull Secret.
func ClientResources(c intent.Config, name, pin string, auth []byte) []kubernetes.Object {
	type fields = kubernetes.Fields
	const group = "rbac.authorization.k8s.io"
	const api = group + "/v1"
	ns := intent.ClientNamespace(name)
	app := c.Applications[name]
	rules := c.EditorRules(name)
	private := c.Registries[app.Package.Registry].Credential != ""
	space := namespace(ns)
	space.Metadata.Labels[EditorClientLabel] = "true"
	account := fields{"automountServiceAccountToken": false}
	path, _ := c.PackagePath(app.Package)
	source := fields{
		"url": "oci://" + path, "interval": "10m0s", "ref": fields{"digest": pin},
		"layerSelector": fields{"mediaType": "application/vnd.cncf.helm.chart.content.v1.tar+gzip", "operation": "copy"},
	}
	if private {
		account["imagePullSecrets"] = []fields{{"name": RegistrySecret}}
		source["secretRef"] = fields{"name": RegistrySecret}
	}
	objects := []kubernetes.Object{space, kubernetes.Resource("v1", "ServiceAccount", ns, ClientAccount, account)}
	objects = append(objects, charts(ns, resourceVerbs())...)
	if private || len(rules) == 0 {
		objects = append(objects, PullSecret(ns, auth))
	}
	release := fields{
		"interval": "10m0s", "releaseName": name, "serviceAccountName": ApplicationInstaller,
		"chartRef":       fields{"kind": "OCIRepository", "name": name},
		"driftDetection": fields{"mode": "enabled"},
		"install":        fields{"crds": "Skip"}, "upgrade": fields{"crds": "Skip"},
		"postRenderers": []fields{{"kustomize": fields{"patches": clientPatches()}}},
	}
	if app.Values != nil {
		release["values"] = app.Values
	}
	objects = append(objects,
		kubernetes.Resource("source.toolkit.fluxcd.io/v1", "OCIRepository", ns, name, fields{"spec": source}),
		kubernetes.Resource("helm.toolkit.fluxcd.io/v2", "HelmRelease", ns, name, fields{"spec": release}),
		kubernetes.Resource(api, "Role", ns, ClientAccount, fields{"rules": rules}),
		kubernetes.Resource(api, "RoleBinding", ns, ClientAccount, fields{
			"roleRef":  fields{"apiGroup": group, "kind": "Role", "name": ClientAccount},
			"subjects": []fields{{"kind": "ServiceAccount", "namespace": ns, "name": ClientAccount}},
		}))
	return owned(c, objects)
}

// The installer may create exactly these workload kinds. Keep account
// selection out of chart values. The client projects its own audience tokens.
func clientPatches() []kustomize.Patch {
	var patches []kustomize.Patch
	for _, kind := range []string{"Deployment", "DaemonSet", "StatefulSet"} {
		patches = append(patches, kustomize.Patch{
			Target: &kustomize.Selector{Group: "apps", Version: "v1", Kind: kind},
			Patch: fmt.Sprintf(`apiVersion: apps/v1
kind: %s
metadata:
  name: client
spec:
  template:
    spec:
      serviceAccountName: %s
      automountServiceAccountToken: false
`, kind, ClientAccount),
		})
	}
	return patches
}
