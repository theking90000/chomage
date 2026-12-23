package definitions

import "github.com/theking90000/chomage/applications/core/api"

// ReleaseSpec is shared by the operator writing a HelmRelease and bootstrap
// checking the exact source, values and account before granting extra rights.
func ReleaseSpec(name, uid string, a coreapi.Application, registry coreapi.Registry, path string) map[string]any {
	type fields = map[string]any
	target := a.WorkloadNamespace(name)
	action := func() fields {
		return fields{"crds": "Skip", "strategy": fields{"name": "RetryOnFailure", "retryInterval": "1m"}}
	}
	spec := fields{
		"interval": "10m", "releaseName": name, "serviceAccountName": target,
		"targetNamespace": target, "storageNamespace": target,
		"chart":          ChartSource(a, registry, path),
		"driftDetection": fields{"mode": "enabled"}, "install": action(), "upgrade": action(),
	}
	if a.Namespace == coreapi.IsolatedNamespace {
		spec["postRenderers"] = []any{fields{"kustomize": fields{"patches": workloadPatches(coreapi.ApplicationAccount(uid))}}}
	}
	if a.Values != nil {
		spec["values"] = a.Values
	}
	return spec
}

// Only isolated clients have a UID-bound runtime account. Charts needing
// an audience-specific token must explicitly project one into their pods.
func workloadPatches(account string) []any {
	type fields = map[string]any
	patch := `[
  {"op":"add","path":"/spec/template/spec/serviceAccountName","value":"` + account + `"},
  {"op":"add","path":"/spec/template/spec/automountServiceAccountToken","value":false}
]`
	var patches []any
	for _, kind := range []string{"Deployment", "StatefulSet", "DaemonSet"} {
		patches = append(patches, fields{
			"target": fields{"group": "apps", "version": "v1", "kind": kind},
			"patch":  patch,
		})
	}
	return patches
}
