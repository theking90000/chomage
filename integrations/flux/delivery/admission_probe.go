package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/uuid"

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
	return k.verifyAdmission(ctx, "PATCH", path, allow, deny, apierrors.IsInvalid)
}

// The API client discards error payloads. Require both a denied probe and
// successful control request before trusting the new admission binding.
func (k client) verifyProvisionerGuard(ctx context.Context) error {
	app := "probe-" + string(uuid.NewUUID())
	ns := kubernetes.Resource("v1", "Namespace", "", intent.ApplicationNamespace(app), nil)
	ns.Metadata.Labels = map[string]string{
		flux.OwnerLabel: intent.Provisioner, intent.ApplicationLabel: app,
		"pod-security.kubernetes.io/enforce": "restricted", "pod-security.kubernetes.io/audit": "restricted",
	}
	allow, _ := json.Marshal(ns)
	ns.Metadata.Labels["chomage.dev/probe"] = "true"
	deny, _ := json.Marshal(ns)
	return k.verifyAdmission(ctx, "POST", "/api/v1/namespaces?dryRun=All", allow, deny, apierrors.IsForbidden)
}

func (k client) verifyAdmission(ctx context.Context, method, path string, allow, deny []byte, rejected func(error) bool) error {
	for range 10 {
		_, err := k.call(ctx, method, path, deny)
		if rejected(err) {
			if _, err := k.call(ctx, method, path, allow); err != nil {
				return errors.New("admission control request failed, access withheld")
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
	return errors.New("admission policy did not reject the dry run, access withheld")
}
