package controller

import (
	"context"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/integrations/flux/source"
)

func Ready(ctx context.Context, api client.Client, obj *unstructured.Unstructured, state, reason, message string) error {
	changed, err := source.SetReady(obj, state, reason, message)
	if err != nil || !changed {
		return err
	}
	err = api.Status().Update(ctx, obj)
	return Diagnostic("update-status", err)
}
