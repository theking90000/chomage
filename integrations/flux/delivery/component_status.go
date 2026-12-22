package delivery

import (
	"github.com/theking90000/chomage/applications/core/api"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// The caller verifies release ownership and placement. A failed read must
// never reach this function as an absent HelmRelease.
func componentStatus(component flux.PlatformComponent, release kubernetes.Fields) ComponentStatus {
	report := func(state, reason string) ComponentStatus {
		return ComponentStatus{Name: component.Name, State: state, Reason: reason}
	}
	pin := field(release, "spec", "chart", "spec", "ref", "digest")
	switch {
	case release == nil:
		return report("Missing", "HelmRelease absent")
	case !fluxsource.ReconciliationEnabled(child(release, "spec")):
		return report("Blocked", "HelmRelease suspended")
	case !coreapi.Digest(pin):
		return report("Blocked", "invalid chart digest")
	case current(release, "HelmRelease", pin):
		return report("Ready", "")
	}
	reason := fluxReason(release, pin)
	switch fluxsource.HealthAtRevision(release, pin) {
	case fluxsource.Stalled, fluxsource.Failed:
		if reason == "" {
			reason = "check HelmRelease conditions"
		}
		return report("Failed", reason)
	}
	if reason != "" {
		return report("Pending", reason)
	}
	if field(release, "status", "lastAttemptedRevisionDigest") != pin {
		return report("Pending", "waiting for chart digest "+pin[:len("sha256:")+12])
	}
	return report("Pending", "waiting for HelmRelease status")
}

// Helm conditions can contain arbitrary errors even in the reason field.
// Only report known codes from the condition that explains current health.
func fluxReason(live kubernetes.Fields, revision string) string {
	var typ string
	switch fluxsource.HealthAtRevision(live, revision) {
	case fluxsource.Stalled:
		typ = "Stalled"
	case fluxsource.Progressing:
		// A stale revision also counts as progressing, even when its
		// last attempt failed. Don't attribute that retry to the new pin.
		key := "lastAttemptedRevision"
		if live["kind"] == "HelmRelease" {
			key = "lastAttemptedRevisionDigest"
		}
		if last := field(live, "status", key); revision != "" && last != "" && last != revision {
			return ""
		}
		typ = "Reconciling"
	case fluxsource.Failed:
		typ = "Ready"
	default:
		return ""
	}
	reason := field(condition(live, typ), "reason")
	switch reason {
	case "Progressing", "ProgressingWithRetry", "DependencyNotReady", "ArtifactFailed",
		"AuthenticationFailed", "GitOperationFailed", "OCIArtifactPullFailed", "OCIArtifactLayerOperationFailed",
		"BuildFailed", "PruneFailed", "ReconciliationFailed", "HealthCheckFailed", "HealthCheckCanceled",
		"InstallFailed", "UpgradeFailed", "TestFailed", "RollbackFailed", "UninstallFailed",
		"RollbackSucceeded", "UninstallSucceeded", "RetriesExceeded", "SourceNotReady",
		"InvalidChartReference", "ValuesError", "ChartPullFailed", "Failed":
		return reason
	}
	return ""
}
