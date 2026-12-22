package delivery

import (
	"context"
	"time"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

type ApplicationHealth struct {
	Ready       int                 `json:"ready"`
	Progressing int                 `json:"progressing"`
	Blocked     int                 `json:"blocked"`
	Failed      int                 `json:"failed"`
	Unknown     int                 `json:"unknown"`
	Details     []ApplicationStatus `json:"details,omitempty"`
}

type ApplicationStatus struct {
	Name    string `json:"name"`
	State   string `json:"state"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

// Take one snapshot of ordinary Applications. Bootstrap neither waits for
// their releases nor changes its convergence decision based on this report.
func (k client) applicationHealth(ctx context.Context) *ApplicationHealth {
	var apps []kubernetes.Object
	for _, name := range k.config.ApplicationNames() {
		if name != coreapi.PlatformName {
			apps = append(apps, kubernetes.Resource(intent.APIVersion("Application"), "Application", coreapi.DefaultWorkloads, name, nil))
		}
	}
	if len(apps) == 0 {
		return nil
	}
	counts := &ApplicationHealth{}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	live, err := k.readAll(ctx, apps)
	for i, app := range apps {
		name := app.Metadata.Name
		status := ApplicationStatus{Name: name, State: "Unknown"}
		switch {
		case err != nil:
			status.Reason, status.Message = "ApplicationReadFailed", "Cannot read Application status. Check Kubernetes access."
		case live[i] == nil:
			status.Reason, status.Message = "ApplicationMissing", "Check whether Flux applied the Application."
		case !fluxsource.SyncedBy(live[i], flux.Binding, coreapi.DefaultSync):
			status.Reason, status.Message = "OwnershipUnverified", "Check Flux ownership of the Application."
		case !fluxsource.SameApplication(k.config.Applications[name], fluxsource.Application(live[i])):
			status.Reason, status.Message = "DeclarationMismatch", "The live declaration differs from this checkout. Check the revision applied by Flux."
		default:
			status.State, status.Reason, status.Message = fluxsource.ApplicationStatus(live[i])
		}
		switch status.State {
		case "Ready":
			counts.Ready++
			continue
		case "Progressing":
			counts.Progressing++
		case "Blocked":
			counts.Blocked++
		case "Failed":
			counts.Failed++
		default:
			counts.Unknown++
		}
		counts.Details = append(counts.Details, status)
	}
	return counts
}
