package updaterapi

import (
	"testing"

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
