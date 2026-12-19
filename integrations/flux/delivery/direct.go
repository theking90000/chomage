package delivery

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/theking90000/chomage/applications/flux"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// The previous core binding emitted one ConfigMap. Keep only the rights
// needed for Flux to prune that exact object while it remains in inventory.
func (k client) platformInInventory(ctx context.Context) (bool, error) {
	g := k.config.GitOps
	o := kubernetes.Resource("kustomize.toolkit.fluxcd.io/v1", "Kustomization", g.SyncNamespace, flux.Binding, nil)
	live, err := k.get(ctx, o)
	if err != nil {
		return false, err
	}
	entries, _ := child(child(live, "status"), "inventory")["entries"].([]any)
	for _, item := range entries {
		entry, _ := item.(map[string]any)
		if entry["id"] == g.WorkloadNamespace+"_chomage-platform__ConfigMap" && entry["v"] == "v1" {
			return true, nil
		}
	}
	return false, nil
}

func withPruneRule(o kubernetes.Object) kubernetes.Object {
	rules := o.Fields["rules"].([]kubernetes.Fields)
	o.Fields = kubernetes.Fields{"rules": append(rules, kubernetes.Fields{"apiGroups": []string{""}, "resources": []string{"configmaps"}, "resourceNames": []string{"chomage-platform"}, "verbs": []string{"get", "delete"}})}
	return o
}

// Only accept the exact previous renderer, under the same manager and UID.
// Active Helm deployments require an explicit handover of release ownership.
func (k client) directBinding(o kubernetes.Object, live kubernetes.Fields) (*action, error) {
	old := o
	var patch kubernetes.Fields
	switch o.Kind {
	case "Kustomization":
		spec := child(live, "spec")
		data, _ := json.Marshal(spec["patches"])
		if fmt.Sprintf("%x", sha256.Sum256(data)) != "ad5bae110d030bad31099c0efc50a67208a1499a401816e4def475af1e7a62b3" {
			return nil, errRole
		}
		old.Fields = kubernetes.Fields{"spec": maps.Clone(child(o.Fields, "spec"))}
		child(old.Fields, "spec")["patches"] = spec["patches"]
		patch = kubernetes.Fields{"op": "remove", "path": "/spec/patches"}
	case "Role":
		if o.Metadata.Name != flux.Reconciler {
			return nil, errRole
		}
		old.Fields = kubernetes.Fields{"rules": []kubernetes.Fields{{"apiGroups": []string{""}, "resources": []string{"configmaps"}, "verbs": []string{"get", "list", "watch", "create", "patch", "update", "delete"}}}}
		if !k.prunePlatform {
			if diff, err := inspect(withPruneRule(o), live); err == nil && diff == nil {
				old = withPruneRule(o)
			}
		}
		patch = kubernetes.Fields{"op": "replace", "path": "/rules", "value": o.Fields["rules"]}
	default:
		return nil, errRole
	}
	if diff, err := inspect(old, live); err != nil || diff != nil {
		return nil, errRole
	}
	change := conditional(o, live)
	change.patch = append(change.patch, patch)
	return change, nil
}

// Once Flux advances the inventory, immediately drop the temporary access.
// An interruption here is recovered by the normal inspection on the next run.
func (k *client) finishPrune(ctx context.Context) error {
	pending, err := k.platformInInventory(ctx)
	if err != nil {
		return err
	}
	if pending {
		return fmt.Errorf("waiting for Flux to prune chomage-platform")
	}
	k.prunePlatform = false
	for _, o := range k.desired() {
		if o.Kind != "Role" || o.Metadata.Name != flux.Reconciler {
			continue
		}
		live, err := k.stable(ctx, o)
		if err != nil {
			return err
		}
		change, err := k.review(o, live)
		if err != nil || change == nil {
			return err
		}
		return k.apply(ctx, *change)
	}
	return errRole
}
