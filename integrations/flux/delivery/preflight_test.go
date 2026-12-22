package delivery

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/distribution"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestBundlePreflightEvidence(t *testing.T) {
	c := demo(t)
	c.Applications[coreapi.PlatformName] = testPlatform()
	c.Registries = map[string]coreapi.Registry{"packages": {Repository: "registry.example.org/product"}}
	objects := (client{config: c}).desired()
	observed := make([]obj, len(objects))
	if observedPlatform(objects, observed).applied(c) {
		t.Fatal("used missing Flux objects as evidence")
	}
	for i, o := range objects {
		observed[i] = serverObject(t, o)
	}
	p := observedPlatform(objects, observed)
	if !p.applied(c) {
		t.Fatal("a current platform should not need a registry read")
	}
	child(p.sync, "status")["lastAttemptedRevision"] = "previous"
	if p.applied(c) {
		t.Fatal("trusted a stale platform sync")
	}
	child(p.sync, "status")["lastAttemptedRevision"] = testPlatform().Digest

	// Simulate passing a successful inspection through Flux installation.
	// Any new read must pass the source check before contacting the Registry.
	checked := BundleCheck{c.PlatformRef(), testPlatform().Version}
	stale := errors.New("unverified checkout")
	check := func() error {
		return checked.Check(t.Context(), c, nil, func(context.Context) error { return stale }, func(string) {
			t.Fatal("contacted the registry")
		})
	}
	must(t, check())
	other := testPlatform()
	other.Digest = "sha256:" + strings.Repeat("a", 64)
	c.Applications[coreapi.PlatformName] = other
	if p.applied(c) || !errors.Is(check(), stale) {
		t.Fatal("previous build authorized a different digest of the same version")
	}
}

func TestIncompatibleBundleAllowsOnlyRevocation(t *testing.T) {
	k, _ := fixture(t, "empty", false)
	k.config.Applications[coreapi.PlatformName] = testPlatform()
	k.config.Registries = map[string]coreapi.Registry{"packages": {Repository: "registry.example.org/product"}}
	previous := map[string]kubernetes.Object{}
	for i, enabled := range []bool{false, true, false} {
		k.config.Cluster.Operator.SelfUpdate = enabled
		if distribution.Includes("updater") {
			k.config.UpdatePolicies = platformPolicies(enabled)
		}
		var changes []action
		for _, o := range k.desired() {
			if before, ok := previous[key(o)]; ok &&
				(o.Metadata.Name == flux.SelfUpdate && o.Kind == "RoleBinding" ||
					o.Metadata.Name == flux.Updater && o.Kind == "Role" && o.Metadata.Namespace == coreapi.DefaultSync) {
				a, err := compareObject(k.config, o, serverObject(t, before))
				must(t, err)
				if a == nil {
					t.Fatal("expected delegation transition")
				}
				changes = append(changes, *a)
			}
			previous[key(o)] = o
			changes = append(changes, action{object: o, create: true})
		}
		want := []int{0, 0, 1}[i]
		if i == 2 && distribution.Includes("updater") {
			want++
		}
		if got := platformRevocations(k.config, changes); len(got) != want {
			t.Fatalf("expected %d revocations, got %d", want, len(got))
		}
	}
}
