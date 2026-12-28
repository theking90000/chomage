package resources

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Revision identifies the exact declaration read from a cluster-scoped resource.
type Revision struct {
	resource   schema.GroupVersionResource
	kind, name string
	uid        types.UID
	version    string
}

// ReadSpec decodes a live declaration into the owning package's spec.
func ReadSpec(ctx context.Context, resource schema.GroupVersionResource, kind, name string, into any) (Revision, error) {
	r := Revision{resource: resource, kind: kind, name: name}
	obj, err := r.get(ctx)
	if err != nil {
		return Revision{}, err
	}
	spec, ok := obj.Object["spec"].(map[string]any)
	if !ok || runtime.DefaultUnstructuredConverter.FromUnstructuredWithValidation(spec, into, true) != nil {
		return Revision{}, fmt.Errorf("invalid %s %s spec", kind, name)
	}
	r.uid, r.version = obj.GetUID(), obj.GetResourceVersion()
	return r, nil
}

// Recheck rejects changes and replacements during a multi-resource read.
func (r Revision) Recheck(ctx context.Context) error {
	obj, err := r.get(ctx)
	if err != nil {
		return err
	}
	if r.uid != obj.GetUID() || r.version != obj.GetResourceVersion() {
		return fmt.Errorf("%s %s changed during read", r.kind, r.name)
	}
	return nil
}

func (r Revision) get(ctx context.Context) (*unstructured.Unstructured, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(validation.IsDNS1123Subdomain(r.name)) != 0 {
		return nil, fmt.Errorf("invalid %s name", r.kind)
	}
	api, err := ClientFromContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot open Resources client for %s %s", r.kind, r.name)
	}
	obj, err := api.Resource(r.resource).Get(ctx, r.name, metav1.GetOptions{})
	if err != nil {
		// The API error body can include submitted data.
		cause := errors.New("read failed")
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case apierrors.IsNotFound(err):
			cause = fs.ErrNotExist
		case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
			cause = fs.ErrPermission
		}
		return nil, fmt.Errorf("get %s %s: %w", r.kind, r.name, cause)
	}
	if obj.GetKind() != r.kind || obj.GetAPIVersion() != r.resource.GroupVersion().String() ||
		obj.GetName() != r.name || obj.GetNamespace() != "" || obj.GetDeletionTimestamp() != nil ||
		obj.GetUID() == "" || obj.GetResourceVersion() == "" {
		return nil, fmt.Errorf("invalid or terminating %s %s", r.kind, r.name)
	}
	return obj, nil
}
