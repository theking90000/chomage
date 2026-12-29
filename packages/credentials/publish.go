package credentials

import (
	"context"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/publish"
	"github.com/theking90000/chomage/packages/resources"
)

// Publish copies a single encrypted Credential to the target supplied by
// publish.WithTarget. It requires no decryption identity.
func Publish(ctx context.Context, ref Ref) (base.Result, error) {
	if !ref.valid() {
		return base.Result{State: base.Blocked, Message: "invalid Credential reference"}, nil
	}
	source, err := resources.ClientFromContext(ctx)
	if err != nil {
		return base.Result{}, err
	}
	obj, err := source.Resource(credentials).Get(ctx, ref.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) || (err == nil && obj.GetDeletionTimestamp() != nil) {
		return base.Result{State: base.Blocked, Message: missingCredential(ref.Name).Error()}, nil
	}
	if err != nil {
		return publish.Failure(ctx, "get inventory Credential/"+ref.Name, err)
	}
	return publish.Spec(ctx, credentials, obj)
}
