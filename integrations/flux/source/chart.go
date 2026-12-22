package source

import "github.com/theking90000/chomage/configuration/intent"

// ChartSource is the HelmRelease chart shared by the Application and API controllers.
func ChartSource(a intent.Application, registry intent.Registry, path string) map[string]any {
	ref := map[string]any{"tag": a.Version}
	if a.Digest != "" {
		ref = map[string]any{"digest": a.Digest}
	}
	spec := map[string]any{"url": "oci://" + path, "ref": ref}
	if registry.Credential != "" {
		spec["secretRef"] = map[string]any{"name": intent.ChartSecret(a.Package.Registry)}
	}
	return map[string]any{
		"kind":     "OCIRepository",
		"metadata": map[string]any{"labels": map[string]any{intent.RegistryLabel: a.Package.Registry}},
		"spec":     spec,
	}
}
