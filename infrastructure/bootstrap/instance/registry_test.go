package instance

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/distribution"
)

func TestDelegatedDeclarations(t *testing.T) {
	const group = "http.chomage.dev"
	c, _ := splitFixture(t)
	reg := c.Registries["packages"]
	reg.APIGroups = map[string]string{group: "http"}
	reg.RuntimeRules = []coreapi.RuntimeRule{{APIGroups: []string{coreapi.Group}, Resources: []string{"machines"}, Verbs: []string{"get"}, ResourceNames: []string{"one"}}}
	c.Registries["packages"] = reg
	files, err := Split(c)
	if err != nil {
		t.Fatal(err)
	}
	files["message.yaml"] = []byte(`apiVersion: http.chomage.dev/v1alpha1
kind: HTTPMessage
metadata: {name: welcome}
spec: {message: Hello}
`)
	got, err := Compile(files)
	if err != nil || len(got.ExternalKinds()) != 1 || got.ExternalKinds()[0].Group != group || got.Registries["packages"].APIGroups[group] != "http" {
		t.Fatal("expected a deferred declaration alongside its provider", err)
	}
	if !reflect.DeepEqual(got.Registries["packages"].RuntimeRules, reg.RuntimeRules) {
		t.Fatal("lost Registry read limits")
	}
	raw, err := os.ReadFile("../../../applications/http/chart/crds/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	local, err := distribution.Catalog().Extend(map[string][]string{"local": {strings.ReplaceAll(string(raw), "http.example.org", group)}})
	if err != nil || got.ValidateExternal(local) != nil {
		t.Fatal("local schemas should verify structure", err)
	}
	unapproved := coreapi.Registry{Repository: reg.Repository}
	if coreapi.ApprovedRegistry(unapproved.Approval("packages"), "packages", reg) {
		t.Fatal("ordinary approval authorized a delegated package")
	}
	if coreapi.ApprovedPackage(unapproved.Approval("packages"), c.Applications["welcome"].Package, reg) ||
		!coreapi.ApprovedPackage(unapproved.Approval("packages"), coreapi.Package{Registry: "packages", Name: "other"}, reg) {
		t.Fatal("delegation approval was not scoped to its exact package")
	}
	c.Registries["mirror"] = reg
	if err := c.Validate(); err == nil {
		t.Fatal("accepted overlapping delegations")
	}
	delete(c.Registries, "mirror")
	c.Applications["second"] = c.Applications["welcome"]
	if err := c.Validate(); err == nil {
		t.Fatal("accepted competing providers")
	}
}

func TestRegistryGroupBoundaries(t *testing.T) {
	for _, group := range []string{
		"chomage.dev", "editor.chomage.dev", "git.chomage.dev", "networking.chomage.dev", "updater.chomage.dev",
		"a.b.chomage.dev", "http.chomage.dev.example.org", "httpchomage.dev", "-http.chomage.dev", "http.chomage.dev.",
		"HTTP.chomage.dev", "http.k8s.io", "http.kubernetes.io", "http.fluxcd.io", "http.x-k8s.io", "http.example.org",
	} {
		if (coreapi.Registry{Repository: "example.org", APIGroups: map[string]string{group: "charts/http"}}).Valid() {
			t.Errorf("delegated invalid group %q", group)
		}
	}
}
