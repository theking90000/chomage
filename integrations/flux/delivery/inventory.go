package delivery

import (
	"strings"

	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const bundleRemedy = ". Update Application/chomage in Git with the version and digest of a compatible release"

// Only the inventory of a successful apply at the selected revision proves
// what the bundle contains. A missing live release alone can be repaired by Flux.
func platformInventory(sync kubernetes.Fields, revision string) deliveryState {
	if !current(sync, "Kustomization", revision) {
		return deliveryState{}
	}
	unverified := deliveryState{"cannot verify the applied release inventory, inspect Kustomization/chomage-platform in chomage-sync", unknown}
	entries, ok := child(child(sync, "status"), "inventory")["entries"].([]any)
	if !ok {
		return unverified
	}
	// Flux identifies each object by namespace_name_group_kind and records
	// its version separately. Never include untrusted inventory text in errors.
	versions := make(map[string]string, len(entries))
	for _, raw := range entries {
		entry, _ := raw.(kubernetes.Fields)
		id, version := field(entry, "id"), field(entry, "v")
		parts := strings.Split(id, "_")
		if len(parts) != 4 || parts[1] == "" || parts[3] == "" || version == "" || versions[id] != "" {
			return unverified
		}
		versions[id] = version
	}
	for _, component := range flux.PlatformComponents() {
		id := component.Namespace + "_" + component.Name + "_helm.toolkit.fluxcd.io_HelmRelease"
		if versions[id] != "v2" {
			return deliveryState{"The selected bundle does not provide HelmRelease/" + component.Name + " (v2) in " + component.Namespace + bundleRemedy, blocked}
		}
		delete(versions, id)
	}
	if len(versions) != 0 {
		return deliveryState{"The selected bundle contains components this CLI does not recognize" + bundleRemedy, blocked}
	}
	return deliveryState{}
}
