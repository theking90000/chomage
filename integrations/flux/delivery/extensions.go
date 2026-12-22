package delivery

import (
	"context"
	"fmt"
	"time"

	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Workload identities can be a prerequisite for observing a HelmRelease.
// Reconcile their grants independently of the APIs discovered afterwards.
func (k client) reconcileExtensions(ctx context.Context, planOnly bool, out *Result) error {
	if k.config.PlatformRef() == "" {
		return nil
	}
	var sync kubernetes.Object
	for _, o := range k.desired() {
		if o.Kind == "Kustomization" && o.Metadata.Name == flux.ExtensionBinding {
			sync = o
			break
		}
	}
	if sync.Kind == "" {
		return errConcurrent
	}
	revision := k.fluxRevision(k.revision)
	deadline := time.Now().Add(3 * time.Minute)
	for {
		live, err := k.stable(ctx, sync)
		if err != nil {
			return err
		}
		if change, err := compareObject(k.config, sync, live); err != nil || change != nil {
			return errConcurrent
		}
		ready := current(live, sync.Kind, revision)
		if k.extensions == nil || ready && k.awaitingPrune {
			selected, err := intent.Discover(ctx, k.readExtension)
			if selected == nil {
				return err
			}
			if err != nil {
				out.Pending = err.Error()
			} else {
				for _, kind := range k.config.ExternalKinds() {
					if selected.Lookup(catalog.GroupKind{Group: kind.Group, Kind: kind.Kind}).Version != kind.Version {
						out.Pending = fmt.Sprintf("waiting for an Application to provide %s %s", kind.APIVersion(), kind.Kind)
						return nil
					}
				}
				k.extensions = selected
				k.awaitingPrune = !ready
				out.Pending = ""
				if err := k.reconcileAccess(ctx, planOnly, out); err != nil || out.Pending != "" || planOnly && len(out.Proposed) > 0 {
					return err
				}
				if ready {
					return nil
				}
			}
		}
		if k.extensions != nil && !ready {
			state := fluxWait(live, revision, "extension Kustomization at the published Git revision")
			if state.stop != "" {
				return state
			}
			out.Pending = state.message
		}
		if planOnly || time.Now().After(deadline) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}

// Only grants derived from the verified checkout and its observed identities
// are eligible. Schema validation of declaration specs stays optional.
func (k client) readExtension(ctx context.Context, api, kind, namespace, name string) (map[string]any, error) {
	o := kubernetes.Resource(api, kind, namespace, name, nil)
	if kind == "ConfigMap" {
		live, err := k.stable(ctx, o)
		if err != nil {
			return nil, err
		}
		for _, want := range k.desired() {
			if key(want) == key(o) {
				if change, err := compareObject(k.config, want, live); err != nil || change != nil {
					return nil, errConcurrent
				}
				return live, nil
			}
		}
		return nil, errConcurrent
	}
	live, err := k.get(ctx, o)
	if err != nil {
		return nil, err
	}
	if kind == "Application" && (!source.SyncedBy(live, flux.Binding, intent.DefaultSync) || !source.SameApplication(k.config.Applications[name], source.Application(live))) {
		return nil, errConcurrent
	}
	return live, nil
}
