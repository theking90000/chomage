package main

import (
	"strings"
	"testing"

	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/integrations/flux/delivery"
)

func TestApplicationBlockerDoesNotBlockPlatform(t *testing.T) {
	r := summary{Mode: "reconcile", Converged: true, Delivery: &delivery.Result{
		Verified: true,
		Applications: &delivery.ApplicationHealth{Blocked: 1, Details: []delivery.ApplicationStatus{
			{Name: "web", State: "Blocked", Reason: "RegistryUnapproved", Message: "Registry/packages requires approval"},
		}},
	}}
	var out strings.Builder
	if code := (command{out: &out}).report(r); code != 0 || !strings.Contains(out.String(), "Platform ready") || !strings.Contains(out.String(), "web · Blocked · Registry/packages requires approval") {
		t.Fatal(code, out.String())
	}
}

func TestMachineStatusDistinguishesUnknown(t *testing.T) {
	r := summary{Nodes: []nodeSummary{{Name: "web", Phase: reconcile.Installed, Healthy: new(false)}}}
	for _, json := range []bool{false, true} {
		var out strings.Builder
		if err := r.print(&out, json); err != nil {
			t.Fatal(err)
		}
		if json {
			if !strings.Contains(out.String(), `"ready": null`) || !strings.Contains(out.String(), `"healthy": false`) {
				t.Fatal(out.String())
			}
		} else if !strings.Contains(out.String(), "Kubernetes ready unknown · Talos healthy false") {
			t.Fatal(out.String())
		}
	}
}
