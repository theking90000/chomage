package delivery

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func (a action) restrictsCRDs() bool {
	return !a.create && a.object.Kind == "ValidatingAdmissionPolicy" && a.object.Metadata.Name == flux.CRDInstaller
}

// comparable has already established the instance, metadata and spec owner.
// Prove that the only difference is removal of this instance's bootstrap
// authority. Never replace an arbitrary CEL expression or the whole policy.
func restrictCRDs(o kubernetes.Object, want, got, live kubernetes.Fields) (*action, error) {
	refuse := errors.New("unrecognized chomage-crds-install policy drift, inspect the admission policy and field ownership before repair")
	if !owned(live, "spec", "validations") {
		return nil, refuse
	}
	validations, _ := child(want, "spec")["validations"].([]any)
	if len(validations) != 1 {
		return nil, refuse
	}
	rule, _ := validations[0].(kubernetes.Fields)
	desired := flux.CRDValidation("")
	if field(rule, "expression") != desired {
		return nil, refuse
	}
	previous := flux.CRDValidation(o.Metadata.Labels[flux.InstanceLabel])
	rule["expression"] = previous // want is a private JSON projection
	if !reflect.DeepEqual(want, got) {
		return nil, refuse
	}
	const path = "/spec/validations/0/expression"
	a := conditional(o, live)
	a.patch = append(a.patch,
		kubernetes.Fields{"op": "test", "path": path, "value": previous},
		kubernetes.Fields{"op": "replace", "path": path, "value": desired})
	return a, nil
}

// Narrowing the policy must not strand an installed definition. Only a
// confirmed absence permits creation by Helm without an ownership check.
func (k client) checkCRDOwners(ctx context.Context) error {
	if k.uids["ValidatingAdmissionPolicyBinding//"+flux.CRDInstaller] == "" {
		return errors.New("cannot verify the CRD installer admission binding")
	}
	var definitions []kubernetes.Object
	for _, name := range flux.CRDNames() {
		definitions = append(definitions, kubernetes.Resource("apiextensions.k8s.io/v1", "CustomResourceDefinition", "", name, nil))
	}
	live, err := k.readAll(ctx, definitions)
	if err != nil {
		return fmt.Errorf("cannot verify CRD ownership before restricting the installer, %w", err)
	}
	for i, crd := range live {
		if crd == nil {
			continue
		}
		labels := child(child(crd, "metadata"), "labels")
		if labels["helm.toolkit.fluxcd.io/name"] != flux.CRDs || labels["helm.toolkit.fluxcd.io/namespace"] != flux.CRDs {
			return fmt.Errorf("CRD %s lacks the expected Flux Helm ownership, inspect its labels and the chomage-crds HelmRelease before restricting the installer", definitions[i].Metadata.Name)
		}
	}
	return nil
}
