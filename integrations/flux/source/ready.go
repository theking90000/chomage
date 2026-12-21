package source

import (
	"maps"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
)

type controllerStatus struct {
	ObservedGeneration int64              `json:"observedGeneration"`
	Conditions         []metav1.Condition `json:"conditions"`
}

// SetReady updates only the Ready condition and observed generation.
// In particular, bootstrap records Network verification independently.
func SetReady(obj *unstructured.Unstructured, state, reason, message string) (bool, error) {
	return SetCondition(obj.Object, metav1.Condition{
		Type: "Ready", Status: metav1.ConditionStatus(state), ObservedGeneration: obj.GetGeneration(),
		Reason: reason, Message: message,
	})
}

// SetCondition gives CLI and controller observations the same generation,
// transition time and no-op behavior. Preserve unrelated status fields.
func SetCondition(obj map[string]any, condition metav1.Condition) (bool, error) {
	raw, _ := obj["status"].(map[string]any)
	var status controllerStatus
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &status); err != nil {
		return false, err
	}
	changed := meta.SetStatusCondition(&status.Conditions, condition)
	if !changed && status.ObservedGeneration == condition.ObservedGeneration {
		return false, nil
	}
	status.ObservedGeneration = condition.ObservedGeneration
	update, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&status)
	if err != nil {
		return false, err
	}
	if raw == nil {
		obj["status"] = update
	} else {
		maps.Copy(raw, update)
	}
	return true, nil
}
