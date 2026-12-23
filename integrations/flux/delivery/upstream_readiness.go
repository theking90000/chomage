package delivery

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	crdv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/theking90000/chomage/integrations/kubernetes"
)

// One upstream definition owns its whole API group. Check discovery as
// well as the CRD name so an aggregated or differently named API conflicts.
func (k client) upstreamReady(ctx context.Context, o kubernetes.Object, live kubernetes.Fields) (bool, error) {
	spec := o.Fields["spec"].(crdv1.CustomResourceDefinitionSpec)
	version := spec.Versions[0]
	conflict := fmt.Errorf("upstream API group %s conflicts with another definition, version or stored data", spec.Group)
	path := "/apis/" + spec.Group
	raw, err := k.call(ctx, "GET", path, nil)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var group metav1.APIGroup
	gv := spec.Group + "/" + version.Name
	if live == nil || json.Unmarshal(raw, &group) != nil || group.Kind != "APIGroup" || group.APIVersion != "v1" || group.Name != spec.Group || len(group.Versions) != 1 || group.Versions[0].GroupVersion != gv || group.Versions[0].Version != version.Name {
		return false, conflict
	}
	status := child(live, "status")
	if stored := status["storedVersions"]; stored != nil && !reflect.DeepEqual(stored, []any{version.Name}) {
		return false, conflict
	}
	if status["storedVersions"] == nil || !reflect.DeepEqual(status["acceptedNames"], child(child(live, "spec"), "names")) {
		return false, nil
	}
	conditions, _ := status["conditions"].([]any)
	current := map[crdv1.CustomResourceDefinitionConditionType]string{}
	for _, raw := range conditions {
		cond, _ := raw.(kubernetes.Fields)
		name := crdv1.CustomResourceDefinitionConditionType(field(cond, "type"))
		if name == "" || current[name] != "" {
			return false, conflict
		}
		current[name] = field(cond, "status")
	}
	if current[crdv1.NamesAccepted] == "False" || current[crdv1.NonStructuralSchema] == "True" || current[crdv1.Terminating] == "True" || current[crdv1.KubernetesAPIApprovalPolicyConformant] == "False" {
		return false, conflict
	}
	if current[crdv1.Established] != "True" || current[crdv1.NamesAccepted] != "True" || o.Metadata.Annotations[crdv1.KubeAPIApprovedAnnotation] != "" && current[crdv1.KubernetesAPIApprovalPolicyConformant] != "True" {
		return false, nil
	}
	raw, err = k.call(ctx, "GET", "/apis/"+gv, nil)
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var list metav1.APIResourceList
	if json.Unmarshal(raw, &list) != nil || list.Kind != "APIResourceList" || list.APIVersion != "v1" || list.GroupVersion != gv {
		return false, conflict
	}
	expected := map[string]bool{spec.Names.Plural: true}
	if version.Subresources != nil && version.Subresources.Status != nil {
		expected[spec.Names.Plural+"/status"] = true
	}
	for _, r := range list.APIResources {
		if !expected[r.Name] || !r.Namespaced || r.Kind != spec.Names.Kind {
			return false, conflict
		}
		delete(expected, r.Name)
	}
	return len(expected) == 0, nil
}
