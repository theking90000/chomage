package delivery

import (
	"strings"
	"testing"

	flux "github.com/theking90000/chomage/integrations/flux/resources"
)

func TestComponentStatus(t *testing.T) {
	component := flux.PlatformComponent{Name: flux.AccessController}
	pin := "sha256:" + strings.Repeat("a", 64)
	ready := obj{"type": "Ready", "status": "True", "reason": "InstallSucceeded", "observedGeneration": int64(2)}
	status := obj{"observedGeneration": int64(2), "lastAttemptedRevisionDigest": pin, "conditions": []any{ready}}
	spec := obj{"chart": obj{"spec": obj{"ref": obj{"digest": pin}}}}
	live := obj{"kind": "HelmRelease", "metadata": obj{"generation": int64(2)}, "spec": spec, "status": status}
	check := func(release obj, state, reason string) {
		t.Helper()
		if got := componentStatus(component, release); got.Name != component.Name || got.State != state || got.Reason != reason {
			t.Fatalf("got %+v, want %s %s", got, state, reason)
		}
	}
	check(nil, "Missing", "HelmRelease absent")
	check(live, "Ready", "")

	// A retry does not erase the failure of the current attempt.
	ready["status"], ready["reason"], ready["message"] = "False", "InstallFailed", "private chart values"
	reconciling := obj{"type": "Reconciling", "status": "True", "reason": "ProgressingWithRetry", "observedGeneration": int64(2)}
	status["conditions"] = []any{ready, reconciling}
	check(live, "Failed", "InstallFailed")
	status["lastAttemptedRevisionDigest"] = "sha256:" + strings.Repeat("b", 64)
	check(live, "Pending", "waiting for chart digest sha256:aaaaaaaaaaaa")

	status["lastAttemptedRevisionDigest"] = pin
	status["conditions"] = []any{ready}
	ready["observedGeneration"] = int64(1)
	check(live, "Pending", "waiting for HelmRelease status")
	ready["observedGeneration"], ready["reason"] = int64(2), "PrivateChartValue"
	check(live, "Failed", "check HelmRelease conditions")
	status["conditions"] = []any{ready, obj{"type": "Stalled", "status": "True", "reason": "RetriesExceeded", "observedGeneration": int64(2)}}
	check(live, "Failed", "RetriesExceeded")
	spec["suspend"] = true
	check(live, "Blocked", "HelmRelease suspended")
}

func TestFluxReason(t *testing.T) {
	ready := obj{"type": "Ready", "status": "False", "reason": "HealthCheckFailed", "message": "untrusted diagnostic", "observedGeneration": int64(1)}
	sync := obj{"kind": "Kustomization", "metadata": obj{"generation": int64(1)},
		"status": obj{"conditions": []any{ready}, "lastAttemptedRevision": "current"}}
	if fluxReason(sync, "current") != "HealthCheckFailed" || fluxReason(sync, "next") != "" {
		t.Fatal("expected a safe reason only for the current attempt")
	}
}
