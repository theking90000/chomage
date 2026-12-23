package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/theking90000/chomage/applications/core/api"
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
	release := kubernetes.Resource("source.toolkit.fluxcd.io/v1", "OCIRepository", coreapi.PlatformNamespace, coreapi.PlatformSource, nil)
	path := collection(release) + "/" + coreapi.PlatformSource + "?dryRun=All&fieldManager=" + manager
	patch := []kubernetes.Fields{{"op": "replace", "path": fluxsource.DigestPath, "value": flux.ProbeDigest}}
	allow, _ := json.Marshal(patch)
	deny, _ := json.Marshal(append(patch, kubernetes.Fields{"op": "replace", "path": "/spec/interval", "value": "9m"}))
	return k.verifyAdmission(ctx, "PATCH", path, allow, deny, apierrors.IsInvalid)
}

// The publisher policy must reject a dry run claiming a delegated writer
// while the same CRD without that label passes ordinary admission.
func (k client) verifyPublisherGuard(ctx context.Context, id string) error {
	type fields = kubernetes.Fields
	const group = "http.example.invalid"
	crd := kubernetes.Resource("apiextensions.k8s.io/v1", "CustomResourceDefinition", "", "httpmessages."+group, fields{"spec": fields{
		"group": group, "scope": "Namespaced",
		"names": fields{"kind": "HTTPMessage", "plural": "httpmessages"},
		"versions": []fields{{"name": "v1", "served": true, "storage": true,
			"schema": fields{"openAPIV3Schema": fields{"type": "object"}}}},
	}})
	allow, _ := json.Marshal(crd)
	crd.Metadata.Labels = map[string]string{coreapi.PublisherLabel: id}
	deny, _ := json.Marshal(crd)
	return k.verifyAdmission(ctx, "POST", collection(crd)+"?dryRun=All&fieldManager="+manager, allow, deny, apierrors.IsForbidden)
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
