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

// CRDNames is the exact set authorized in both RBAC and admission.
func CRDNames() []string {
	names := []string{"applications.chomage.dev"}
	for _, resource := range instanceResources {
		names = append(names, resource+".chomage.dev")
	}
	return names
}

// CRDValidation describes the permitted owners of an existing definition.
// A nonempty UID is only for recognizing an outstanding bootstrap handoff.
// New policies always require Helm ownership on update.
func CRDValidation(bootstrapUID string) string {
	owners := []string{}
	if bootstrapUID != "" {
		owners = append(owners, fmt.Sprintf(`(oldObject.metadata.labels[?'chomage.dev/owner'].orValue('') == 'bootstrap' &&
   oldObject.metadata.labels[?'chomage.dev/instance'].orValue('') == '%s')`, bootstrapUID))
	}
	owners = append(owners, fmt.Sprintf(`(oldObject.metadata.labels[?'helm.toolkit.fluxcd.io/name'].orValue('') == '%s' &&
   oldObject.metadata.labels[?'helm.toolkit.fluxcd.io/namespace'].orValue('') == '%s')`, CRDs, CRDs))
	return fmt.Sprintf(`object.metadata.name in ['%s'] &&
 object.spec.group == 'chomage.dev' && object.spec.scope == 'Namespaced' &&
 (!has(object.spec.conversion) || object.spec.conversion.strategy == 'None') &&
 (oldObject == null ||
  %s)`, strings.Join(CRDNames(), "', '"), strings.Join(owners, " ||\n  "))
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
	return []kubernetes.Object{
		kubernetes.Resource(admission, "ValidatingAdmissionPolicy", "", CRDInstaller, fields{"spec": fields{
			"failurePolicy": "Fail",
			"matchConstraints": fields{"matchPolicy": "Equivalent", "objectSelector": fields{}, "namespaceSelector": fields{},
				"resourceRules": []fields{{"apiGroups": []string{group}, "apiVersions": []string{"v1"}, "resources": []string{"customresourcedefinitions"}, "operations": []string{"CREATE", "UPDATE"}, "scope": "Cluster"}}},
			"matchConditions": []fields{{"name": "installer", "expression": "request.userInfo.username == '" + sa + "'"}},
			"validations":     []fields{{"expression": CRDValidation(""), "reason": "Forbidden", "message": "Only the dedicated Chomage API definitions may be installed"}},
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
			{"apiGroups": []string{group}, "resources": []string{"customresourcedefinitions"}, "resourceNames": CRDNames(), "verbs": []string{"get", "patch", "update"}},
		}}),
		kubernetes.Resource(rbac, "ClusterRoleBinding", "", CRDInstaller, binding("ClusterRole")),
	}
}
