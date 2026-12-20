package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

type ApplicationHealth struct {
	Ready   int `json:"ready"`
	Failed  int `json:"failed"`
	Unknown int `json:"unknown"`
}

// Take one snapshot of ordinary Applications. Bootstrap neither waits for
// their releases nor changes its convergence decision based on this report.
func (k client) applicationHealth(ctx context.Context) *ApplicationHealth {
	g := k.config.GitOps
	var apps []kubernetes.Object
	for name := range k.config.Applications {
		if name != intent.PlatformName && !k.config.HasPermissions(name) {
			apps = append(apps, kubernetes.Resource(intent.LocalAPIVersion, "Application", g.WorkloadNamespace, name, nil))
		}
	}
	if len(apps) == 0 {
		return nil
	}
	counts := &ApplicationHealth{Unknown: len(apps)}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	live, err := k.readAll(ctx, apps)
	if err != nil {
		return counts
	}
	for i, obj := range live {
		want := k.config.Applications[apps[i].Metadata.Name]
		if !fluxsource.SyncedBy(obj, flux.Binding, g.SyncNamespace) || !sameApplication(want, fluxsource.Application(obj)) {
			continue
		}
		switch fluxsource.Health(obj) {
		case fluxsource.Ready:
			counts.Ready++
		case fluxsource.Failed:
			counts.Failed++
		}
	}
	counts.Unknown = len(apps) - counts.Ready - counts.Failed
	return counts
}

// Compare the wire representation so a YAML integer and its JSON number
// compare equally, including inside arbitrary chart values.
func sameApplication(want, got intent.Application) bool {
	a, err := json.Marshal(want)
	if err != nil {
		return false
	}
	b, err := json.Marshal(got)
	return err == nil && bytes.Equal(a, b)
}
