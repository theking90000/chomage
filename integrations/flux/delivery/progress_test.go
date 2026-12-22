package delivery

import (
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
)

func TestPlatformProgress(t *testing.T) {
	k, api := fixture(t, "empty", false)
	k.config.Registries = map[string]coreapi.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	k.config.Applications = map[string]coreapi.Application{coreapi.PlatformName: testPlatform()}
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
	components := flux.PlatformComponents()
	last := components[len(components)-1]
	release := "HelmRelease/" + last.Namespace + "/" + last.Name
	ready := condition(api.live[release], "Ready")
	ready["status"], ready["reason"], ready["message"] = "False", "InstallFailed", marker
	api.pods = []any{obj{"spec": obj{"serviceAccountName": flux.Operator}, "status": obj{
		"containerStatuses": []any{obj{"state": obj{"waiting": obj{"reason": "ImagePullBackOff", "message": marker}}}},
	}}}
	state := check()
	if state.stop != "" || !strings.Contains(state.message, "InstallFailed") {
		t.Fatal("retry hidden by pending sibling", state)
	}
	if len(out.Components) != len(components) {
		t.Fatal("incomplete distribution status", out.Components)
	}
	for _, component := range components {
		name, want := component.Name, "Ready"
		switch name {
		case flux.Operator:
			want = "Pending · ImagePullBackOff"
		case flux.AccessController:
			want = "Missing"
		case last.Name:
			want = "Failed · InstallFailed"
		}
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
	child(api.live[release], "spec")["suspend"] = true
	if state := check(); state.stop != blocked || !strings.Contains(state.message, last.Name) {
		t.Fatal("pending component hid a blocker", state)
	}
}
