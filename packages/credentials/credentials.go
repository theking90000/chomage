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

// Ref selects a Credential by name in the current inventory.
type Ref struct {
	Name string
}

func (r Ref) valid() bool {
	return len(validation.IsDNS1123Subdomain(r.Name)) == 0
}

// Purpose identifies encrypted Credential values when preparing an opener.
const Purpose = "credential/v1"

// Seal prepares spec.encrypted for the selected public recipients.
func Seal(ctx context.Context, ref Ref, value []byte, recipients cryptography.Recipients) (string, error) {
	if !ref.valid() {
		return "", cryptography.ErrInvalid
	}
	sealed, err := recipients.SealNamed(ctx, Purpose, ref.Name, value)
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
	obj, err := api.Resource(credentials).Get(ctx, ref.Name, metav1.GetOptions{})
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
		return nil, fmt.Errorf("get Credential %s: %w", ref.Name, cause)
	}
	if obj.GetAPIVersion() != credentials.GroupVersion().String() || obj.GetKind() != "Credential" ||
		obj.GetNamespace() != "" || obj.GetName() != ref.Name || obj.GetDeletionTimestamp() != nil {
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
	return opener.OpenNamed(ctx, Purpose, ref.Name, sealed)
}
