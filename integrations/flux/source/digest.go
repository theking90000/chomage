// Package source shares Flux source, delegation and status checks between bootstrap and the operator.
package source

import (
	"errors"

	"github.com/theking90000/chomage/applications/core/api"
)

const DigestPath = "/spec/ref/digest"

// DigestChange returns the single JSON Patch operation to append to the
// caller's UID and resourceVersion tests. An unchanged release needs no write.
func DigestChange(current, desired string) (map[string]any, error) {
	if !coreapi.Digest(current) || !coreapi.Digest(desired) {
		return nil, errors.New("invalid or missing platform artifact digest")
	}
	if current == desired {
		return nil, nil
	}
	return map[string]any{"op": "replace", "path": DigestPath, "value": desired}, nil
}
