package delivery

import (
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
)

func TestPlatformInventory(t *testing.T) {
	k, f := fixture(t, "empty", false)
	k.config.Registries = map[string]coreapi.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	k.config.Applications = map[string]coreapi.Application{coreapi.PlatformName: testPlatform()}
	for _, o := range k.desired() {
		f.expected[key(o)] = o
		f.live[key(o)] = serverObject(t, o)
	}
	f.platformChildren(k)
	sync := f.live[bundleSync]
	status := child(sync, "status")
	inventory := child(status, "inventory")
	entries := inventory["entries"].([]any)
	withoutAccess := slices.DeleteFunc(slices.Clone(entries), func(e any) bool {
		return e.(obj)["id"] == "chomage-system_chomage-access_helm.toolkit.fluxcd.io_HelmRelease"
	})
	pin := testPlatform().Digest
	check := func(want stopCode) {
		t.Helper()
		if got := platformInventory(sync, pin); got.stop != want || strings.Contains(got.message, marker) {
			t.Fatalf("want %q, got %v", want, got)
		}
	}
	check("")
	inventory["entries"] = []any{obj{"id": marker, "v": "v2"}}
	check(unknown)
	delete(status, "inventory")
	check(unknown)
	status["inventory"] = inventory
	inventory["entries"] = withoutAccess
	status["lastAttemptedRevision"] = "older"
	check("")
	status["lastAttemptedRevision"] = pin
	status["lastAppliedRevision"] = "older"
	check("")
	status["lastAppliedRevision"] = pin
	condition(sync, "Ready")["status"] = "Unknown"
	check("")
	condition(sync, "Ready")["status"] = "True"

	// Flux can report Ready for a bundle missing a required component.
	// A surviving HelmRelease from another revision cannot fill that gap.
	state, err := k.bundleStatus(t.Context(), f.live[bundleSource], f.live[schemaSync], sync)
	must(t, err)
	if state.stop != blocked || !strings.Contains(state.message, "Application/chomage") ||
		!strings.Contains(state.message, "HelmRelease/"+flux.AccessController) || len(f.writes) != 0 {
		t.Fatal("incompatible bundle did not stop verification", state)
	}
}
