package main

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/flux/source"
)

func ready(ctx context.Context, api client.Client, obj *object, state, reason, message string) error {
	changed, err := source.SetReady(obj, state, reason, message)
	if err != nil || !changed {
		return err
	}
	err = api.Status().Update(ctx, obj, client.FieldOwner(intent.OperatorName))
	return diagnostic("update-status", err)
}
