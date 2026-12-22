package delivery

import (
	"context"
	"errors"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/integrations/flux/release"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// BundleCheck carries a successful inspection across Flux installation
// and delivery in one CLI run. It never authorizes a write.
type BundleCheck struct{ ref, version string }

func (b *BundleCheck) Check(ctx context.Context, c instance.Config, auth map[string][]byte, verify func(context.Context) error, step func(string)) error {
	selected := BundleCheck{c.PlatformRef(), c.Applications[coreapi.PlatformName].Version}
	if selected.ref != "" && selected == *b {
		return ctx.Err()
	}
	if err := verify(ctx); err != nil {
		return err
	}
	step("Checking the pinned Application/chomage bundle against this CLI")
	if err := release.CheckPlatform(ctx, c, auth); err != nil {
		if errors.Is(err, release.ErrIncompatible) {
			return deliveryState{"Application/chomage selects a " + err.Error() + bundleRemedy, blocked}
		}
		return deliveryState{"Cannot verify Application/chomage, " + err.Error(), unknown}
	}
	*b = selected
	return nil
}

type platformSnapshot struct{ source, schemas, sync kubernetes.Fields }

func observedPlatform(objects []kubernetes.Object, observed []kubernetes.Fields) platformSnapshot {
	var p platformSnapshot
	for i, o := range objects {
		if o.Metadata.Namespace != coreapi.PlatformNamespace {
			continue
		}
		switch {
		case o.Kind == "OCIRepository" && o.Metadata.Name == coreapi.PlatformSource:
			p.source = observed[i]
		case o.Kind == "Kustomization" && o.Metadata.Name == coreapi.CRDSource:
			p.schemas = observed[i]
		case o.Kind == "Kustomization" && o.Metadata.Name == coreapi.PlatformSource:
			p.sync = observed[i]
		}
	}
	return p
}

func (p platformSnapshot) selected(c instance.Config) bool {
	return p.source != nil && field(p.source, "spec", "ref", "digest") == c.Applications[coreapi.PlatformName].Digest
}

// After planInventory has verified ownership, a successful sync at this
// exact digest lets us use the live inventory instead of fetching the bundle.
func (p platformSnapshot) applied(c instance.Config) bool {
	return p.selected(c) && current(p.source, "OCIRepository", "") &&
		current(p.sync, "Kustomization", field(p.source, "status", "artifact", "revision"))
}

// Only withdraw authority when the bundle cannot be verified. Both patches
// retain their UID and resource version checks and go through ordinary dispatch.
func platformRevocations(c instance.Config, changes []action) []action {
	var revoke []action
	for _, a := range changes {
		o := a.object
		if a.create || a.uid == "" || len(a.patch) == 0 {
			continue
		}
		switch key(o) {
		case "RoleBinding/" + coreapi.PlatformNamespace + "/" + flux.SelfUpdate:
			if !c.Cluster.Operator.SelfUpdate {
				revoke = append(revoke, a)
			}
		case "Role/" + coreapi.DefaultSync + "/" + flux.Updater:
			if !updaterapi.PlatformDelegated(c.UpdatePolicies) {
				revoke = append(revoke, a)
			}
		}
	}
	return revoke
}
