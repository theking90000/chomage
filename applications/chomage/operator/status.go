package main

import (
	"context"
	"maps"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/configuration/intent"
)

type controllerStatus struct {
	ObservedGeneration int64              `json:"observedGeneration"`
	Conditions         []metav1.Condition `json:"conditions"`
}

func (c controller) status(ctx context.Context, app *object, state, reason string) error {
	return ready(ctx, c.Client, app, state, reason, "")
}

// Only Ready and the observed generation belong to these controllers.
// In particular, bootstrap records Network verification independently.
func ready(ctx context.Context, api client.Client, obj *object, state, reason, message string) error {
	raw, _ := obj.Object["status"].(fields)
	var status controllerStatus
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &status); err != nil {
		return err
	}
	generation := obj.GetGeneration()
	changed := meta.SetStatusCondition(&status.Conditions, metav1.Condition{
		Type: "Ready", Status: metav1.ConditionStatus(state), ObservedGeneration: generation,
		Reason: reason, Message: message,
	})
	if !changed && status.ObservedGeneration == generation {
		return nil
	}
	status.ObservedGeneration = generation
	update, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&status)
	if err != nil {
		return err
	}
	if raw == nil {
		obj.Object["status"] = update
	} else {
		maps.Copy(raw, update)
	}
	err = api.Status().Update(ctx, obj, client.FieldOwner(intent.OperatorName))
	return diagnostic("update-status", err)
}
