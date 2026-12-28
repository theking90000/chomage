package publish

import (
	"context"
	"errors"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/metadata"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
)

type withdrawal struct {
	api          metadata.ResourceInterface
	name, target string
	uid          types.UID
	version      string
	terminating  bool
}

// Discover independently of the declarations, including the last object of
// a kind. Inspect each resource once even when the API serves several versions.
func withdraw(ctx context.Context, discover *discovery.DiscoveryClient, api metadata.Interface, owner string, desired map[string]bool) (base.Result, error) {
	lists, err := discover.ServerPreferredResourcesWithContext(ctx)
	if err != nil {
		return failure(ctx, "discover inventory", err)
	}
	var removals []withdrawal
	for _, list := range lists {
		gv, err := schema.ParseGroupVersion(list.GroupVersion)
		if err != nil {
			return base.Result{}, errors.New("invalid inventory discovery response")
		}
		for _, resource := range list.APIResources {
			if !publishable(resource) {
				continue
			}
			kind := gv.WithKind(resource.Kind).GroupKind().String()
			client := api.Resource(gv.WithResource(resource.Name))
			stale, err := omitted(ctx, client, kind, owner, desired)
			if err != nil {
				return failure(ctx, "list "+kind, err)
			}
			removals = append(removals, stale...)
		}
	}

	// Finish the entire scan first. A replacement or a change of ownership
	// invalidates the observed UID or resource version at the API boundary.
	var results []base.Result
	for _, obj := range removals {
		if obj.terminating {
			results = append(results, base.Result{State: base.Blocked, Message: "waiting for deletion of " + obj.target})
			continue
		}
		err := obj.api.Delete(ctx, obj.name, metav1.DeleteOptions{
			Preconditions: &metav1.Preconditions{UID: &obj.uid, ResourceVersion: &obj.version},
		})
		if err != nil && !apierrors.IsNotFound(err) {
			result, err := failure(ctx, "delete "+obj.target, err)
			return compose.Merge(append(results, result)...), err
		}
		results = append(results, base.Result{State: base.Pending, Message: "withdrawing " + obj.target})
	}
	return compose.Merge(results...), nil
}

func omitted(ctx context.Context, api metadata.ResourceInterface, kind, owner string, desired map[string]bool) ([]withdrawal, error) {
	var stale []withdrawal
	opts := metav1.ListOptions{Limit: 500}
	for {
		page, err := api.List(ctx, opts)
		if err != nil {
			return nil, err
		}
		for i := range page.Items {
			obj := &page.Items[i]
			target := kind + "/" + obj.Name
			if obj.Annotations[ownerKey] != owner || desired[target] {
				continue
			}
			if obj.Name == "" || obj.Namespace != "" || obj.UID == "" || obj.ResourceVersion == "" {
				return nil, errors.New("incomplete resource metadata")
			}
			stale = append(stale, withdrawal{
				api: api, name: obj.Name, target: target, uid: obj.UID,
				version: obj.ResourceVersion, terminating: obj.DeletionTimestamp != nil,
			})
		}
		if page.Continue == "" {
			if page.RemainingItemCount != nil && *page.RemainingItemCount > 0 {
				return nil, errors.New("incomplete inventory page")
			}
			return stale, nil
		}
		if page.Continue == opts.Continue {
			return nil, errors.New("inventory pagination stalled")
		}
		opts.Continue = page.Continue
	}
}
