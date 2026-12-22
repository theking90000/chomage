package updaterapi

import (
	"slices"
	"testing"

	"github.com/Masterminds/semver/v3"
	"github.com/theking90000/chomage/applications/core/api"
)

func TestIsolatedApplication(t *testing.T) {
	apps := map[string]coreapi.Application{"welcome": {Namespace: coreapi.IsolatedNamespace}}
	p := UpdatePolicy{Applications: []string{"welcome"}, Track: UpdateTrack{Tag: "main"}, Interval: "12h", Mode: "Automatic"}
	if err := ValidateUpdatePolicies(map[string]UpdatePolicy{"weekly": p}, apps); err == nil {
		t.Fatal("accepted automatic updates for an isolated Application")
	}
	p.Mode = "Notify"
	if err := ValidateUpdatePolicies(map[string]UpdatePolicy{"weekly": p}, apps); err != nil {
		t.Fatal(err)
	}
}

func TestPlatformDelegation(t *testing.T) {
	p := UpdatePolicy{Applications: []string{"welcome", coreapi.PlatformName}, Track: UpdateTrack{Tag: "main"}, Interval: "12h", Mode: "Automatic"}
	policies := map[string]UpdatePolicy{"weekly": p}
	if err := p.Validate(); err != nil || !PlatformDelegated(policies) {
		t.Fatal("missing delegation for automatic platform updates", err)
	}
	delete(policies, "weekly")
	if PlatformDelegated(policies) {
		t.Fatal("retained delegation after policy removal")
	}
	p.Mode = "Notify"
	policies["weekly"] = p
	if err := p.Validate(); err != nil || PlatformDelegated(policies) {
		t.Fatal("a notification policy must leave publication disabled", err)
	}
	p.Mode = "Automatic"
	p.Applications = []string{"welcome"}
	policies["weekly"] = p
	if err := p.Validate(); err != nil || PlatformDelegated(policies) {
		t.Fatal("retained delegation after removing the platform target", err)
	}
}

func TestFluxConstraints(t *testing.T) {
	current := semver.MustParse("1.2.4")
	for _, test := range []struct {
		track          string
		accept, reject []string
	}{
		{"patch", []string{"1.2.4", "1.2.5"}, []string{"1.2.3", "1.3.0", "2.0.0"}},
		{"minor", []string{"1.2.4", "1.3.0"}, []string{"1.2.3", "2.0.0"}},
		{"stable", []string{"1.2.4", "2.0.0"}, []string{"1.2.3"}},
		{"2.x || 1.2.x", []string{"2.0.0", "1.2.5"}, []string{"1.2.3", "1.3.0", "3.0.0"}},
		{"1.2.0 - 1.3.0", []string{"1.2.4", "1.3.0"}, []string{"1.2.3", "1.3.1"}},
	} {
		track := UpdateTrack{Semver: test.track}
		if err := track.Validate(); err != nil {
			t.Fatal(test.track, err)
		}
		constraint, err := semver.NewConstraint(track.Constraint(current))
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range append(test.accept, test.reject...) {
			if constraint.Check(semver.MustParse(v)) != slices.Contains(test.accept, v) {
				t.Errorf("%s unexpected result for %s", constraint, v)
			}
		}
	}
	for _, raw := range []string{"", " ", "1.x ||", "|| 2.x", "1.x || a b || 2.x"} {
		if (UpdateTrack{Semver: raw}).Validate() == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}
