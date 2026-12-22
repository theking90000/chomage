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
