// Package credentials resolves a named encrypted value for its caller.
package credentials

import (
	"context"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/cryptography"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

// New maintains only the Credential definition.
func New() base.Reconciler { return resources.Definitions(definitions) }

var credentials = schema.GroupVersionResource{Group: "credentials.chomage.dev", Version: "v1", Resource: "credentials"}

// Ref names a Credential within a caller-supplied trust scope.
type Ref struct {
	Scope, Namespace, Name string
}

func (r Ref) valid() bool {
	return r.Scope != "" && len(validation.IsDNS1123Label(r.Namespace)) == 0 && len(validation.IsDNS1123Subdomain(r.Name)) == 0
}

// Binding is the exact identity to allow when preparing an opener.
func (r Ref) Binding() cryptography.Binding {
	return cryptography.Binding{Purpose: "credential/v1", Context: map[string]string{
		"scope": r.Scope, "namespace": r.Namespace, "name": r.Name,
	}}
}

// Seal prepares spec.encrypted for the selected public recipients.
func Seal(ctx context.Context, ref Ref, value []byte, recipients ...string) (string, error) {
	if !ref.valid() {
		return "", cryptography.ErrInvalid
	}
	sealed, err := cryptography.Seal(ctx, ref.Binding(), value, recipients...)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// Resolve reads the current declaration on every call. The caller owns the
// returned bytes and should clear them after use.
func Resolve(ctx context.Context, ref Ref, opener cryptography.Opener) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !ref.valid() {
		return nil, cryptography.ErrInvalid
	}
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return nil, errors.New("cannot open Resources client for Credential lookup")
	}
	obj, err := api.Resource(credentials).Namespace(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
	if err != nil {
		// The server may echo submitted data. Report only the operation and target.
		cause := errors.New("read failed")
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case apierrors.IsNotFound(err):
			cause = fs.ErrNotExist
		case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
			cause = fs.ErrPermission
		}
		return nil, fmt.Errorf("get Credential %s/%s: %w", ref.Namespace, ref.Name, cause)
	}
	if obj.GetAPIVersion() != credentials.GroupVersion().String() || obj.GetKind() != "Credential" ||
		obj.GetNamespace() != ref.Namespace || obj.GetName() != ref.Name || obj.GetDeletionTimestamp() != nil {
		return nil, cryptography.ErrInvalid
	}
	encoded, ok, err := unstructured.NestedString(obj.Object, "spec", "encrypted")
	if err != nil || !ok || len(encoded) > base64.StdEncoding.EncodedLen(cryptography.MaxSealed) {
		return nil, cryptography.ErrInvalid
	}
	sealed, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || base64.StdEncoding.EncodeToString(sealed) != encoded {
		return nil, cryptography.ErrInvalid
	}
	return opener.Open(ctx, ref.Binding(), sealed)
}
