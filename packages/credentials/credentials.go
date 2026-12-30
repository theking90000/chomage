// Package credentials resolves a named encrypted value for its caller.
package credentials

import (
	"context"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"slices"

	"filippo.io/age"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/controller"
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

const maxEncoded = 349528 // spec.encrypted.maxLength in crds/credentials.yaml

type missingCredential string

func (name missingCredential) Error() string {
	return "Credential/" + string(name) + " is missing from the current inventory"
}

func (missingCredential) Unwrap() error { return fs.ErrNotExist }

var errInvalid = errors.New("invalid or inaccessible Credential")

// ErrNoMatchingIdentity lets consumers distinguish an unavailable key from a damaged value.
var ErrNoMatchingIdentity = cryptography.ErrNoMatchingIdentity

type identitiesKey struct{}

// WithIdentities replaces the age identities available to Resolve.
// Supplying none removes inherited decryption access.
func WithIdentities(ctx context.Context, identities ...age.Identity) context.Context {
	return context.WithValue(ctx, identitiesKey{}, slices.Clone(identities))
}

// Resolve returns the exact age plaintext. The caller should clear it after use.
func Resolve(ctx context.Context, ref Ref) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !ref.valid() {
		return nil, errInvalid
	}
	identities, _ := ctx.Value(identitiesKey{}).([]age.Identity)
	if len(identities) == 0 {
		return nil, fmt.Errorf("decrypt Credential %s: %w", ref.Name, ErrNoMatchingIdentity)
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
			return nil, missingCredential(ref.Name)
		case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
			cause = fs.ErrPermission
		}
		return nil, fmt.Errorf("get Credential %s: %w", ref.Name, cause)
	}
	if obj.GetAPIVersion() != credentials.GroupVersion().String() || obj.GetKind() != "Credential" ||
		obj.GetNamespace() != "" || obj.GetName() != ref.Name || obj.GetDeletionTimestamp() != nil {
		return nil, errInvalid
	}
	encoded, ok, err := unstructured.NestedString(obj.Object, "spec", "encrypted")
	if err != nil || !ok || len(encoded) > maxEncoded {
		return nil, errInvalid
	}
	sealed, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || base64.StdEncoding.EncodeToString(sealed) != encoded {
		return nil, errInvalid
	}
	payload, err := cryptography.Decrypt(sealed, identities...)
	if errors.Is(err, ErrNoMatchingIdentity) {
		return nil, ErrNoMatchingIdentity
	}
	if err != nil {
		return nil, errInvalid
	}
	if err := ctx.Err(); err != nil {
		clear(payload)
		return nil, err
	}
	return payload, nil
}

// Watches observes changes to the encrypted values used by consumers.
func Watches() []controller.Watch {
	return []controller.Watch{{Resource: credentials}}
}
