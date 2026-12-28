package publish

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	v1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
)

type item struct {
	api dynamic.ResourceInterface
	obj *unstructured.Unstructured
}

func key(obj *unstructured.Unstructured) string {
	return obj.GroupVersionKind().GroupKind().String() + "/" + obj.GetName()
}

// Apply reconciles all declarations in a dedicated Resources inventory.
// Supply the complete set. An empty set removes every declaration.
func Apply(ctx context.Context, objects []unstructured.Unstructured) (base.Result, error) {
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	defs, err := api.Resource(v1.SchemeGroupVersion.WithResource("customresourcedefinitions")).List(ctx, metav1.ListOptions{})
	if err != nil {
		return failure(ctx, "list definitions", err)
	}

	// Read instances once per kind, even when the last declaration is gone.
	kinds := map[schema.GroupVersionKind]dynamic.ResourceInterface{}
	remaining := map[string]item{}
	for _, raw := range defs.Items {
		var def v1.CustomResourceDefinition
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(raw.Object, &def); err != nil {
			return base.Result{}, errors.New("invalid resource definition")
		}
		if def.Spec.Scope != v1.ClusterScoped {
			continue
		}
		var client dynamic.ResourceInterface
		for _, version := range def.Spec.Versions {
			if version.Served {
				gv := schema.GroupVersion{Group: def.Spec.Group, Version: version.Name}
				client = api.Resource(gv.WithResource(def.Spec.Names.Plural))
				kinds[gv.WithKind(def.Spec.Names.Kind)] = client
			}
		}
		if client == nil {
			return base.Result{State: base.Blocked, Message: "no served version for " + def.Name}, nil
		}
		list, err := client.List(ctx, metav1.ListOptions{})
		if err != nil {
			return failure(ctx, "list "+def.Name, err)
		}
		for i := range list.Items {
			obj := &list.Items[i]
			remaining[key(obj)] = item{client, obj}
		}
	}

	return syncDeclarations(ctx, objects, kinds, remaining)
}

func syncDeclarations(ctx context.Context, objects []unstructured.Unstructured,
	kinds map[schema.GroupVersionKind]dynamic.ResourceInterface, remaining map[string]item,
) (base.Result, error) {
	var results []base.Result
	var changes []item
	seen := map[string]bool{}
	for i := range objects {
		want := objects[i].DeepCopy()
		id := key(want)
		if seen[id] {
			return base.Result{}, fmt.Errorf("duplicate %s", id)
		}
		seen[id] = true
		meta, _ := want.Object["metadata"].(map[string]any)
		if _, status := want.Object["status"]; status || want.GetName() == "" {
			return base.Result{}, fmt.Errorf("declaration %d requires metadata.name and cannot set status", i+1)
		}
		for field := range meta {
			if field != "name" && field != "labels" && field != "annotations" {
				return base.Result{}, fmt.Errorf("%s has unsupported metadata", id)
			}
		}
		client := kinds[want.GroupVersionKind()]
		if client == nil {
			results = append(results, base.Result{State: base.Blocked, Message: "missing inventory definition for " + want.GroupVersionKind().String()})
			continue
		}
		live := remaining[id].obj
		delete(remaining, id)
		change := item{client, want}
		if live != nil && live.GetDeletionTimestamp() != nil {
			return base.Result{State: base.Blocked, Message: "waiting for deletion of " + id}, nil
		}
		same, err := change.matches(ctx, live)
		if err != nil {
			return failure(ctx, "validate "+id, err)
		}
		if same {
			continue
		}
		changes = append(changes, change)
	}

	for _, change := range changes {
		if _, err := change.write(ctx, nil); err != nil {
			return failure(ctx, "publish "+key(change.obj), err)
		}
		results = append(results, base.Result{State: base.Pending, Message: "published " + key(change.obj)})
	}
	// Wait for a fresh pass to confirm every declaration before deleting.
	if len(results) != 0 {
		return compose.Merge(results...), nil
	}
	for id, old := range remaining {
		if old.obj.GetDeletionTimestamp() != nil {
			results = append(results, base.Result{State: base.Blocked, Message: "waiting for deletion of " + id})
			continue
		}
		uid, version := old.obj.GetUID(), old.obj.GetResourceVersion()
		err := old.api.Delete(ctx, old.obj.GetName(), metav1.DeleteOptions{
			Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &version},
		})
		if err != nil && !apierrors.IsNotFound(err) {
			return failure(ctx, "delete "+id, err)
		}
		results = append(results, base.Result{State: base.Pending, Message: "deleted " + id})
	}
	return compose.Merge(results...), nil
}

func (i item) matches(ctx context.Context, live *unstructured.Unstructured) (bool, error) {
	if live != nil {
		// Keep the observed resource version, server metadata and status.
		meta := i.obj.Object["metadata"].(map[string]any)
		for k, value := range live.Object["metadata"].(map[string]any) {
			if k != "labels" && k != "annotations" {
				meta[k] = value
			}
		}
		if status, ok := live.Object["status"]; ok {
			i.obj.Object["status"] = status
		}
		// Resources serves the same declaration across API versions.
		live.SetAPIVersion(i.obj.GetAPIVersion())
		if reflect.DeepEqual(i.obj.Object, live.Object) {
			return true, nil
		}
	}

	// Let the API validate the declaration and fill in schema defaults.
	preview, err := i.write(ctx, []string{metav1.DryRunAll})
	if err != nil || live == nil {
		return false, err
	}
	preview.SetManagedFields(nil)
	live.SetManagedFields(nil)
	return reflect.DeepEqual(preview.Object, live.Object), nil
}

func (i item) write(ctx context.Context, dryRun []string) (*unstructured.Unstructured, error) {
	if i.obj.GetResourceVersion() == "" {
		return i.api.Create(ctx, i.obj, metav1.CreateOptions{DryRun: dryRun, FieldValidation: metav1.FieldValidationStrict})
	}
	return i.api.Update(ctx, i.obj, metav1.UpdateOptions{DryRun: dryRun, FieldValidation: metav1.FieldValidationStrict})
}

// API errors can echo the contents of a declaration.
func failure(ctx context.Context, operation string, err error) (base.Result, error) {
	if ctx.Err() != nil {
		return base.Result{}, ctx.Err()
	}
	msg := fmt.Sprintf("%s: %s", operation, apierrors.ReasonForError(err))
	if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) || apierrors.IsConflict(err) ||
		apierrors.IsInvalid(err) || apierrors.IsBadRequest(err) || apierrors.IsNotFound(err) {
		return base.Result{State: base.Blocked, Message: msg}, nil
	}
	return base.Result{}, errors.New(msg)
}
