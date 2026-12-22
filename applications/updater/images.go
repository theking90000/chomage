package main

import (
	"context"
	"errors"
	"reflect"
	"regexp"
	"strings"

	"github.com/Masterminds/semver/v3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/integrations/flux/source"
)

const (
	imageAPI     = "image.toolkit.fluxcd.io/v1"
	imagePrefix  = "chomage-update-"
	managedLabel = updaterapi.Group + "/managed"
	stableTag    = `^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`
)

func imageResource(kind string) *object {
	o := &object{}
	o.SetAPIVersion(imageAPI)
	o.SetKind(kind)
	return o
}

// Each Application belongs to one UpdatePolicy. Its children have the same
// name, and disappear with that policy even if the updater is offline.
func imageChildren(parent *object, p updaterapi.UpdatePolicy, name, path, secret string, current *semver.Version) []*object {
	child := func(kind string, spec fields) *object {
		o := imageResource(kind)
		o.SetName(imagePrefix + name)
		o.SetNamespace(parent.GetNamespace())
		o.SetLabels(map[string]string{managedLabel: "true"})
		o.SetOwnerReferences([]metav1.OwnerReference{{
			APIVersion: parent.GetAPIVersion(), Kind: parent.GetKind(), Name: parent.GetName(),
			UID: parent.GetUID(), Controller: new(true),
		}})
		o.Object["spec"] = spec
		return o
	}
	repository := fields{"image": path, "interval": p.Interval, "provider": "generic", "exclusionList": []any{}}
	if secret != "" {
		repository["secretRef"] = fields{"name": secret}
	}
	selection := fields{
		"imageRepositoryRef": fields{"name": imagePrefix + name},
		// Detect overwritten stable tags as well as new builds of a branch.
		"digestReflectionPolicy": "Always",
		"interval":               p.Interval,
	}
	if p.Track.Tag != "" {
		selection["filterTags"] = fields{"pattern": "^" + regexp.QuoteMeta(p.Track.Tag) + "$"}
		selection["policy"] = fields{"alphabetical": fields{"order": "asc"}}
	} else {
		selection["filterTags"] = fields{"pattern": stableTag}
		selection["policy"] = fields{"semver": fields{"range": p.Track.Constraint(current)}}
	}
	return []*object{child("ImageRepository", repository), child("ImagePolicy", selection)}
}

func owned(parent, child *object) bool {
	ref := metav1.GetControllerOf(child)
	return ref != nil && ref.APIVersion == parent.GetAPIVersion() && ref.Kind == parent.GetKind() &&
		ref.Name == parent.GetName() && parent.GetUID() != "" && ref.UID == parent.GetUID()
}

// Preserve Flux's status and finalizers. A successful write still requires
// Flux to observe the new generation before its selection can be consumed.
func (c controller) reconcileImage(ctx context.Context, parent, desired *object) (*object, error) {
	live := imageResource(desired.GetKind())
	err := c.live.Get(ctx, client.ObjectKeyFromObject(desired), live)
	if apierrors.IsNotFound(err) {
		return nil, c.Create(ctx, desired)
	}
	if err != nil {
		return nil, err
	}
	if !owned(parent, live) {
		return nil, errImageOwner
	}
	if live.GetDeletionTimestamp() != nil {
		return nil, nil
	}
	labels := live.GetLabels()
	if labels[managedLabel] == "true" && reflect.DeepEqual(live.Object["spec"], desired.Object["spec"]) {
		return live, nil
	}
	if labels == nil {
		labels = map[string]string{}
	}
	labels[managedLabel] = "true"
	live.SetLabels(labels)
	live.Object["spec"] = desired.Object["spec"]
	return nil, c.Update(ctx, live)
}

var errImageOwner = errors.New("image resource belongs to another owner")

func (c controller) reflectImages(ctx context.Context, parent *object, images []*object, result observation) observation {
	for i, desired := range images {
		live, err := c.reconcileImage(ctx, parent, desired)
		if errors.Is(err, errImageOwner) {
			return result.with("False", "DiscoveryConflict", "Verify ownership of "+desired.GetKind()+"/"+desired.GetName())
		}
		if err != nil {
			return result.with("Unknown", "DiscoveryUnavailable", "Check the Flux image APIs and updater permissions")
		}
		images[i] = live
	}
	for _, live := range images {
		if live != nil {
			switch source.Health(live.Object) {
			case source.Ready:
				continue
			case source.Failed, source.Stalled:
				return result.with("False", "DiscoveryFailed", "Inspect Flux "+live.GetKind()+"/"+live.GetName())
			}
		}
		return result.with("Unknown", "WaitingForFlux", "Waiting for Flux to scan the repository and select a release")
	}
	return result
}

// A withdrawn target or revoked Registry must stop polling. A failed
// observation leaves its existing children intact.
func (c controller) pruneImages(ctx context.Context, parent *object, results []observation) error {
	keep := map[string]bool{}
	for _, r := range results {
		switch r.Reason {
		case "RegistryUnapproved", "RegistryNotFound", "ApplicationMissing":
		default:
			keep[imagePrefix+r.Name] = true
		}
	}
	for _, kind := range []string{"ImagePolicy", "ImageRepository"} {
		var list unstructured.UnstructuredList
		list.SetGroupVersionKind(imageResource(kind + "List").GroupVersionKind())
		if err := c.live.List(ctx, &list, client.InNamespace(parent.GetNamespace())); err != nil {
			return errors.New("cannot list Flux image resources")
		}
		for i := range list.Items {
			o := &list.Items[i]
			if keep[o.GetName()] || !strings.HasPrefix(o.GetName(), imagePrefix) || !owned(parent, o) || o.GetDeletionTimestamp() != nil {
				continue
			}
			uid, rv := o.GetUID(), o.GetResourceVersion()
			if uid == "" || rv == "" || !c.unchanged(ctx, parent) {
				return errors.New("cannot verify obsolete image resource")
			}
			if err := c.Delete(ctx, o, client.Preconditions{UID: &uid, ResourceVersion: &rv}); client.IgnoreNotFound(err) != nil {
				return errors.New("cannot confirm removal of obsolete image resource")
			}
		}
	}
	return nil
}
