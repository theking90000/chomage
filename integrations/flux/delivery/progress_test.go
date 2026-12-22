package delivery

import (
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
)

func TestPlatformProgress(t *testing.T) {
	k, api := fixture(t, "empty", false)
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	k.config.Applications = map[string]intent.Application{intent.PlatformName: testPlatform()}
	for _, o := range k.desired() {
		api.expected[key(o)] = o
		api.live[key(o)] = serverObject(t, o)
	}
	api.platformChildren(k)
	var lines []string
	var out Result
	k.reportComponents = out.componentReporter(func(line string) { lines = append(lines, line) })
	check := func() deliveryState {
		t.Helper()
		state, err := k.bundleStatus(t.Context(), api.live[bundleSource], api.live[schemaSync], api.live[bundleSync])
		must(t, err)
		if len(api.writes) != 0 || strings.Contains(strings.Join(lines, " "), marker) || strings.Contains(state.message, marker) {
			t.Fatal("unsafe observation")
		}
		return state
	}

	// The bundle includes access. Flux can repair this missing release.
	const access = "HelmRelease/chomage-system/chomage-access"
	previous := api.live[access]
	delete(api.live, access)
	delete(api.live[operatorRelease], "status")
	const updater = "HelmRelease/chomage-updater/chomage-updater"
	ready := condition(api.live[updater], "Ready")
	ready["status"], ready["reason"], ready["message"] = "False", "InstallFailed", marker
	api.pods = []any{obj{"spec": obj{"serviceAccountName": flux.Operator}, "status": obj{
		"containerStatuses": []any{obj{"state": obj{"waiting": obj{"reason": "ImagePullBackOff", "message": marker}}}},
	}}}
	state := check()
	if state.stop != "" || !strings.Contains(state.message, "InstallFailed") {
		t.Fatal("retry hidden by pending sibling", state)
	}
	for name, want := range map[string]string{
		flux.Operator: "Pending · ImagePullBackOff", flux.AccessController: "Missing",
		flux.Editor: "Ready", flux.Updater: "Failed · InstallFailed",
	} {
		if !slices.ContainsFunc(lines, func(s string) bool { return strings.HasPrefix(s, name+" · "+want) }) {
			t.Fatal("missing component status", name, lines)
		}
	}
	lines = nil
	check()
	if len(lines) != 0 {
		t.Fatal("repeated identical status", lines)
	}
	api.live[access] = previous
	check()
	if !slices.Equal(lines, []string{flux.AccessController + " · Ready"}) {
		t.Fatal("expected only the restored component", lines)
	}
	child(api.live[updater], "spec")["suspend"] = true
	if state := check(); state.stop != blocked || !strings.Contains(state.message, flux.Updater) {
		t.Fatal("pending component hid a blocker", state)
	}
}
