package flux

import (
	"fmt"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	CRDs           = intent.CRDNamespace
	CRDInstaller   = "chomage-crds-install"
	CRDChartDigest = "sha256:a059af4259653b6f36a47fe7dcde3afde5ae6b704ddfadd82591965de468a82a"
)

// The chart owns schemas. This is the instance reconciler's permission list.
// Applications have their own grant because they delegate workload creation.
var instanceResources = []string{
	"clusters", "registries", "machines", "retiredmachines", "clustermembers", "clusteraccesses",
	"networks", "networkmembers", "tunnels", "keys", "repositoryapplications",
}

func crdResources(c intent.Config, verbs []string) []kubernetes.Object {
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
	// RBAC cannot limit CREATE by name. Admission also prevents taking over
	// unrelated definitions during the transition from bootstrap to Helm.
	allowed := fmt.Sprintf(`object.metadata.name in ['%s'] &&
 object.spec.group == 'chomage.dev' && object.spec.scope == 'Namespaced' &&
 (!has(object.spec.conversion) || object.spec.conversion.strategy == 'None') &&
 (oldObject == null ||
  (oldObject.metadata.labels[?'chomage.dev/owner'].orValue('') == 'bootstrap' &&
   oldObject.metadata.labels[?'chomage.dev/instance'].orValue('') == '%s') ||
  (oldObject.metadata.labels[?'helm.toolkit.fluxcd.io/name'].orValue('') == '%s' &&
   oldObject.metadata.labels[?'helm.toolkit.fluxcd.io/namespace'].orValue('') == '%s'))`,
		strings.Join(names, "', '"), c.Cluster.Trust.SystemUID, CRDs, CRDs)
	release := pinnedRelease(CRDs, CRDInstaller, CRDs, nil)
	delete(release, "values")
	for _, phase := range []string{"install", "upgrade"} {
		release[phase] = fields{"crds": "CreateReplace", "strategy": fields{"name": "RetryOnFailure", "retryInterval": "1m"}}
	}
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
		chartSource(c, CRDs, CRDs, CRDs, CRDChartDigest),
		kubernetes.Resource("helm.toolkit.fluxcd.io/v2", "HelmRelease", CRDs, CRDs, fields{"spec": release}),
	}
}
