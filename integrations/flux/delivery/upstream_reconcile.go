package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	crdv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/integrations/flux/release"
)

func upstreamDescription(a action) string {
	labels, annotations := a.object.Metadata.Labels, a.object.Metadata.Annotations
	op := "upgrade"
	if a.create {
		op = "create"
	}
	return fmt.Sprintf("%s upstream CRD %s for Application/%s (UID %s) from %s@%s, spec %s", op, a.object.Metadata.Name, labels[coreapi.ApplicationLabel], labels[coreapi.ApplicationUIDLabel], annotations[upstreamSource], annotations[upstreamDigest], annotations[upstreamSpec])
}

// Access reconciliation has inspected the pinned charts for this revision.
// Keep grants independent. The private files never enter the public catalog.
// No request means no write, including when a previous owner disappears.
func (k client) reconcileUpstream(ctx context.Context, planOnly bool, out *Result) error {
	var changes []action
	var pending []string
	if out.Pending != "" {
		pending = append(pending, out.Pending)
	}
	owners := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(k.config.Applications)) {
		pin := k.config.Applications[name]
		delegated := len(k.config.Registries[pin.Package.Registry].RuntimeRules) > 0
		if name != coreapi.PlatformName && (pin.Namespace == "" || pin.Namespace == coreapi.IsolatedNamespace && delegated) && pin.Digest != "" {
			if _, err := k.chartAnnotations(ctx, name); err != nil {
				return err
			}
		}
		if _, ok := k.charts[name][release.UpstreamCRDs]; !ok {
			continue
		}
		files := k.upstream[name]
		if len(files) == 0 {
			return fmt.Errorf("Application/%s has no verified upstream files", name)
		}
		g, err := k.releaseIdentity(ctx, name)
		if err != nil {
			return err
		}
		if g.uid == "" {
			pending = append(pending, "Waiting for Flux to apply Application/"+name+" before reviewing upstream definitions")
			out.Pending = strings.Join(pending, ". ")
			return nil
		}
		for _, file := range files {
			o, err := upstreamObject(k.config, name, g.uid, file)
			if err != nil {
				return fmt.Errorf("Application/%s upstream definition, %w", name, err)
			}
			group := o.Fields["spec"].(crdv1.CustomResourceDefinitionSpec).Group
			if owner := owners[group]; owner != "" {
				return fmt.Errorf("conflicting upstream definitions for %s from Application/%s and Application/%s", group, owner, name)
			}
			owners[group] = name
			live, err := k.get(ctx, o)
			if err != nil {
				return err
			}
			k.uids[key(o)] = field(live, "metadata", "uid")
			change, err := inspect(o, live)
			if err != nil {
				return err
			}
			ready, err := k.upstreamReady(ctx, o, live)
			if err != nil {
				return err
			}
			if live != nil && !ready {
				pending = append(pending, "Waiting for the established upstream API "+o.Metadata.Name)
			} else if change != nil {
				changes = append(changes, *change)
			}
		}
	}
	for _, a := range changes {
		out.Proposed = append(out.Proposed, upstreamDescription(a))
		if planOnly {
			continue
		}
		if err := k.approveUpstream(ctx, a); err != nil {
			return err
		}
		o := a.object
		live, err := k.stable(ctx, o)
		if err != nil {
			return err
		}
		if changed, err := inspect(o, live); err != nil || changed != nil {
			return errConcurrent
		}
		ready, err := k.upstreamReady(ctx, o, live)
		if err != nil {
			return err
		}
		out.Applied = append(out.Applied, "verified stored "+o.Metadata.Name+" at "+o.Metadata.Annotations[upstreamDigest])
		if !ready {
			pending = append(pending, "Waiting for the established upstream API "+o.Metadata.Name)
		}
	}
	out.Pending = strings.Join(pending, ". ")
	return nil
}

func (k client) approveUpstream(ctx context.Context, a action) error {
	if k.approve == nil {
		return errors.New("interactive approval required for upstream definitions")
	}
	o := a.object
	raw, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return errUpstream
	}
	if err := k.approve(ctx, string(raw)+"\nApprove "+upstreamDescription(a)+"?"); err != nil {
		return err
	}
	if err := k.checkSource(ctx); err != nil {
		return err
	}
	name := o.Metadata.Labels[coreapi.ApplicationLabel]
	if _, err := k.chartAnnotations(ctx, name); err != nil {
		return err
	}
	g, err := k.releaseIdentity(ctx, name)
	if err != nil {
		return err
	}
	if g.uid != o.Metadata.Labels[coreapi.ApplicationUIDLabel] || g.digest != o.Metadata.Annotations[upstreamDigest] {
		return errConcurrent
	}
	live, err := k.stable(ctx, o)
	if err != nil {
		return err
	}
	ready, err := k.upstreamReady(ctx, o, live)
	if err != nil {
		return err
	}
	if !a.create && !ready {
		return errConcurrent
	}
	if err := k.checkDispatch(ctx); err != nil {
		return err
	}
	return k.applyOnce(ctx, a)
}
