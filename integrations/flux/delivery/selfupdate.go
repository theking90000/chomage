package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func (a action) grantsSelfUpdate() bool {
	return a.object.Kind == "RoleBinding" && a.object.Metadata.Name == flux.SelfUpdate && a.object.Fields["subjects"] != nil
}

// Admission policy registration is asynchronous. Before binding the role,
// require a successful digest-only dry run and rejection of an extra field.
func (k client) verifySourceGuard(ctx context.Context) error {
	release := kubernetes.Resource("source.toolkit.fluxcd.io/v1", "OCIRepository", intent.OperatorNamespace, intent.PlatformSource, nil)
	path := collection(release) + "/" + intent.PlatformSource + "?dryRun=All&fieldManager=" + manager
	patch := []kubernetes.Fields{{"op": "replace", "path": fluxsource.DigestPath, "value": flux.ProbeDigest}}
	allow, _ := json.Marshal(patch)
	deny, _ := json.Marshal(append(patch, kubernetes.Fields{"op": "replace", "path": "/spec/interval", "value": "9m"}))
	for range 10 {
		_, err := k.call(ctx, "PATCH", path, deny)
		if apierrors.IsInvalid(err) {
			if _, err := k.call(ctx, "PATCH", path, allow); err != nil {
				return errors.New("operator admission check failed on a digest-only dry run, access withheld")
			}
			return nil
		}
		if err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return errors.New("operator admission policy is not enforcing digest-only updates, access withheld")
}
