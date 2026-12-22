package resources

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const CRDInstaller = "chomage-crds-install"

// CRDNames is the exact set authorized in both RBAC and admission.
func CRDNames() []string {
	var names []string
	for _, d := range distribution.Catalog().Kinds() {
		names = append(names, d.Resource+"."+d.Group)
	}
	return names
}

// Flux may apply only our namespaced APIs, and must never take over a foreign CRD.
func crdValidation() string {
	var allowed []string
	for _, d := range distribution.Catalog().Kinds() {
		allowed = append(allowed, strconv.Quote(d.Resource+"."+d.Group+"/"+d.Kind+"/"+d.Version))
	}
	return fmt.Sprintf(`object.metadata.name == object.spec.names.plural + '.' + object.spec.group &&
 size(object.spec.versions) == 1 && object.spec.versions[0].served && object.spec.versions[0].storage &&
 object.metadata.name + '/' + object.spec.names.kind + '/' + object.spec.versions[0].name in [%s] &&
 object.spec.scope == 'Namespaced' &&
 (!has(object.spec.conversion) || object.spec.conversion.strategy == 'None') &&
 (oldObject == null ||
  (oldObject.metadata.labels[?'kustomize.toolkit.fluxcd.io/name'].orValue('') == '%s' &&
   oldObject.metadata.labels[?'kustomize.toolkit.fluxcd.io/namespace'].orValue('') == '%s'))`, strings.Join(allowed, ", "), coreapi.CRDSource, coreapi.PlatformNamespace)
}

func crdResources() []kubernetes.Object {
	type fields = kubernetes.Fields
	const rbac = "rbac.authorization.k8s.io/v1"
	const admission = "admissionregistration.k8s.io/v1"
	const group = "apiextensions.k8s.io"
	const sa = "system:serviceaccount:" + coreapi.PlatformNamespace + ":" + CRDInstaller
	subjects := []fields{{"kind": "ServiceAccount", "name": CRDInstaller, "namespace": coreapi.PlatformNamespace}}
	binding := fields{"subjects": subjects, "roleRef": fields{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": CRDInstaller}}
	return []kubernetes.Object{
		kubernetes.Resource(admission, "ValidatingAdmissionPolicy", "", CRDInstaller, fields{"spec": fields{
			"failurePolicy": "Fail",
			"matchConstraints": fields{"matchPolicy": "Equivalent", "objectSelector": fields{}, "namespaceSelector": fields{},
				"resourceRules": []fields{{"apiGroups": []string{group}, "apiVersions": []string{"v1"}, "resources": []string{"customresourcedefinitions"}, "operations": []string{"CREATE", "UPDATE"}, "scope": "Cluster"}}},
			"matchConditions": []fields{{"name": "installer", "expression": "request.userInfo.username == '" + sa + "'"}},
			"validations":     []fields{{"expression": crdValidation(), "reason": "Forbidden", "message": "Only the dedicated Chomage API definitions may be installed"}},
		}}),
		kubernetes.Resource(admission, "ValidatingAdmissionPolicyBinding", "", CRDInstaller, fields{"spec": fields{
			"policyName": CRDInstaller, "validationActions": []string{"Deny"},
		}}),
		kubernetes.Resource("v1", "ServiceAccount", coreapi.PlatformNamespace, CRDInstaller, fields{"automountServiceAccountToken": false}),
		kubernetes.Resource(rbac, "ClusterRole", "", CRDInstaller, fields{"rules": []fields{
			{"apiGroups": []string{group}, "resources": []string{"customresourcedefinitions"}, "verbs": []string{"create", "list", "watch"}},
			{"apiGroups": []string{group}, "resources": []string{"customresourcedefinitions"}, "resourceNames": CRDNames(), "verbs": []string{"get", "patch", "update"}},
		}}),
		kubernetes.Resource(rbac, "ClusterRoleBinding", "", CRDInstaller, binding),
	}
}
