package resources

import (
	"fmt"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	CRDs         = intent.CRDNamespace
	CRDInstaller = "chomage-crds-install"
)

// The chart owns schemas. This is the instance reconciler's permission list.
// Applications have their own grant because they delegate workload creation.
var instanceResources = []string{
	"clusters", "registries", "machines", "retiredmachines", "clustermembers", "clusteraccesses",
	"networks", "networkmembers", "tunnels", "keys", "repositoryapplications",
}

func crdResources(verbs []string) []kubernetes.Object {
	type fields = kubernetes.Fields
	const rbac = "rbac.authorization.k8s.io/v1"
	const admission = "admissionregistration.k8s.io/v1"
	const group = "apiextensions.k8s.io"
	const sa = "system:serviceaccount:" + CRDs + ":" + CRDInstaller
	subjects := []fields{{"kind": "ServiceAccount", "name": CRDInstaller, "namespace": CRDs}}
	binding := func(kind string) fields {
		return fields{"subjects": subjects, "roleRef": fields{"apiGroup": "rbac.authorization.k8s.io", "kind": kind, "name": CRDInstaller}}
	}
	names := []string{"applications.chomage.dev"}
	for _, resource := range instanceResources {
		names = append(names, resource+".chomage.dev")
	}
	// Admission restricts creation by name and updates by chart ownership.
	allowed := fmt.Sprintf(`object.metadata.name in ['%s'] &&
 object.spec.group == 'chomage.dev' && object.spec.scope == 'Namespaced' &&
 (!has(object.spec.conversion) || object.spec.conversion.strategy == 'None') &&
 (oldObject == null ||
  (oldObject.metadata.labels[?'helm.toolkit.fluxcd.io/name'].orValue('') == '%s' &&
   oldObject.metadata.labels[?'helm.toolkit.fluxcd.io/namespace'].orValue('') == '%s'))`,
		strings.Join(names, "', '"), CRDs, CRDs)
	return []kubernetes.Object{
		kubernetes.Resource(admission, "ValidatingAdmissionPolicy", "", CRDInstaller, fields{"spec": fields{
			"failurePolicy": "Fail",
			"matchConstraints": fields{"matchPolicy": "Equivalent", "objectSelector": fields{}, "namespaceSelector": fields{},
				"resourceRules": []fields{{"apiGroups": []string{group}, "apiVersions": []string{"v1"}, "resources": []string{"customresourcedefinitions"}, "operations": []string{"CREATE", "UPDATE"}, "scope": "Cluster"}}},
			"matchConditions": []fields{{"name": "installer", "expression": "request.userInfo.username == '" + sa + "'"}},
			"validations":     []fields{{"expression": allowed, "reason": "Forbidden", "message": "Only the dedicated Chomage API definitions may be installed"}},
		}}),
		kubernetes.Resource(admission, "ValidatingAdmissionPolicyBinding", "", CRDInstaller, fields{"spec": fields{
			"policyName": CRDInstaller, "validationActions": []string{"Deny"},
		}}),
		kubernetes.Resource("v1", "ServiceAccount", CRDs, CRDInstaller, fields{"automountServiceAccountToken": false}),
		kubernetes.Resource(rbac, "Role", CRDs, CRDInstaller, fields{"rules": []fields{
			{"apiGroups": []string{""}, "resources": []string{"secrets"}, "verbs": verbs},
		}}),
		kubernetes.Resource(rbac, "RoleBinding", CRDs, CRDInstaller, binding("Role")),
		kubernetes.Resource(rbac, "ClusterRole", "", CRDInstaller, fields{"rules": []fields{
			{"apiGroups": []string{group}, "resources": []string{"customresourcedefinitions"}, "verbs": []string{"create", "list", "watch"}},
			{"apiGroups": []string{group}, "resources": []string{"customresourcedefinitions"}, "resourceNames": names, "verbs": []string{"get", "patch", "update"}},
		}}),
		kubernetes.Resource(rbac, "ClusterRoleBinding", "", CRDInstaller, binding("ClusterRole")),
	}
}
