package resources

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/fluxcd/pkg/apis/kustomize"

	"github.com/theking90000/chomage/configuration/intent"
)

// Target selects the documents. The strategic merge directive removes each
// match from the rendered inventory, regardless of its file or document index.
func exclude(kind, name string) kustomize.Patch {
	return kustomize.Patch{
		Target: &kustomize.Selector{Group: "chomage.dev", Version: "v1", Kind: kind, Name: name},
		Patch:  fmt.Sprintf("$patch: delete\napiVersion: %s\nkind: %s\nmetadata:\n  name: excluded\n", intent.LocalAPIVersion, kind),
	}
}

// Permission is interpreted only by bootstrap. Its clients run under dedicated
// installers and must leave the ordinary Application controller's inventory.
func instancePatches(c intent.Config) []kustomize.Patch {
	patches := []kustomize.Patch{exclude("Permission", ".*")}
	names := make([]string, 0, len(c.Permissions))
	for _, permission := range c.Permissions {
		names = append(names, permission.Application)
	}
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		patches = append(patches, exclude("Application", name))
	}
	return patches
}

// ProtectedApplications recognizes only the exact patches bootstrap writes.
// Foreign selectors, arbitrary instructions and noncanonical ordering must
// never authorize a repair of the instance Kustomization.
func ProtectedApplications(patches any) ([]string, bool) {
	items, ok := patches.([]any)
	if !ok || len(items) == 0 || !reflect.DeepEqual(items[0], fluxSpec(exclude("Permission", ".*"))) {
		return nil, false
	}
	var names []string
	for _, item := range items[1:] {
		patch, _ := item.(map[string]any)
		target, _ := patch["target"].(map[string]any)
		name, _ := target["name"].(string)
		if !intent.Name(name) || intent.BootstrapApplication(name) || len(names) > 0 && name <= names[len(names)-1] ||
			!reflect.DeepEqual(item, fluxSpec(exclude("Application", name))) {
			return nil, false
		}
		names = append(names, name)
	}
	return names, true
}
