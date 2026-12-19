// Package reconcile contains the operator release logic shared by both reconcilers.
package reconcile

import (
	"errors"

	"github.com/theking90000/chomage/configuration/intent"
)

const ImagePath = "/spec/values/image/digest"

// ImageChange returns the single JSON Patch operation to append to the
// caller's UID and resourceVersion tests. An unchanged release needs no write.
func ImageChange(current, desired string) (map[string]any, error) {
	if !intent.Digest(current) || !intent.Digest(desired) {
		return nil, errors.New("invalid or missing operator image digest")
	}
	if current == desired {
		return nil, nil
	}
	return map[string]any{"op": "replace", "path": ImagePath, "value": desired}, nil
}
