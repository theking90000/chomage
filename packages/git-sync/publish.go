package gitsync

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/publish"
	"github.com/theking90000/chomage/packages/resources"
)

// Resources maintains the inventory definition without reconciling Flux locally.
func Resources() base.Reconciler { return resources.Definitions(definitions) }

// Publish seeds the cluster with GitSync declarations and their SSH credentials.
func Publish() base.Reconciler { return kubernetes.Reconciler(publishInventory) }

func publishInventory(ctx context.Context, target dynamic.Interface) (base.Result, error) {
	source, err := resources.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	list, err := source.Resource(syncs).List(ctx, metav1.ListOptions{})
	if err != nil {
		return publish.Failure(ctx, "list inventory GitSync", err)
	}
	ctx = publish.WithTarget(ctx, target)
	var results []base.Result
	for i := range list.Items {
		obj := &list.Items[i]
		if obj.GetDeletionTimestamp() != nil {
			continue
		}
		ref, _, err := unstructured.NestedString(obj.Object, "spec", "credentials")
		if err != nil {
			return base.Result{State: base.Blocked, Message: "invalid credentials reference on GitSync/" + obj.GetName()}, nil
		}
		if ref != "" {
			result, err := credentials.Publish(ctx, credentials.Ref{Name: ref})
			if err != nil {
				return base.Result{}, err
			}
			if result.State != base.Converged {
				results = append(results, result)
				continue
			}
		}
		result, err := publish.Spec(ctx, syncs, obj)
		if err != nil {
			return base.Result{}, err
		}
		results = append(results, result)
	}
	return compose.Merge(results...), nil
}
