package resources

import (
	"fmt"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const CRDInstaller = "chomage-crds-install"

// Applications have a separate grant because they delegate workload creation.
func instanceResources() []string {
	var names []string
	for _, d := range intent.ResourceKinds() {
		if d.Kind != "Application" {
			names = append(names, d.Resource)
		}
	}
	return names
}

// CRDNames is the exact set authorized in both RBAC and admission.
func CRDNames() []string {
	var names []string
	for _, d := range intent.ResourceKinds() {
		names = append(names, d.Resource+".chomage.dev")
	}
	return names
}

// Flux may apply only our namespaced APIs, and must never take over a foreign CRD.
func crdValidation(names []string) string {
	return fmt.Sprintf(`object.metadata.name in ['%s'] &&
 object.spec.group == 'chomage.dev' && object.spec.scope == 'Namespaced' &&
 (!has(object.spec.conversion) || object.spec.conversion.strategy == 'None') &&
 (oldObject == null ||
  (oldObject.metadata.labels[?'kustomize.toolkit.fluxcd.io/name'].orValue('') == '%s' &&
   oldObject.metadata.labels[?'kustomize.toolkit.fluxcd.io/namespace'].orValue('') == '%s'))`, strings.Join(names, "', '"), intent.CRDSource, intent.PlatformNamespace)
}

func crdResources(names []string) []kubernetes.Object {
	type fields = kubernetes.Fields
	const rbac = "rbac.authorization.k8s.io/v1"
	const admission = "admissionregistration.k8s.io/v1"
	const group = "apiextensions.k8s.io"
	const sa = "system:serviceaccount:" + intent.PlatformNamespace + ":" + CRDInstaller
	subjects := []fields{{"kind": "ServiceAccount", "name": CRDInstaller, "namespace": intent.PlatformNamespace}}
	binding := fields{"subjects": subjects, "roleRef": fields{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": CRDInstaller}}
	return []kubernetes.Object{
		kubernetes.Resource(admission, "ValidatingAdmissionPolicy", "", CRDInstaller, fields{"spec": fields{
			"failurePolicy": "Fail",
			"matchConstraints": fields{"matchPolicy": "Equivalent", "objectSelector": fields{}, "namespaceSelector": fields{},
				"resourceRules": []fields{{"apiGroups": []string{group}, "apiVersions": []string{"v1"}, "resources": []string{"customresourcedefinitions"}, "operations": []string{"CREATE", "UPDATE"}, "scope": "Cluster"}}},
			"matchConditions": []fields{{"name": "installer", "expression": "request.userInfo.username == '" + sa + "'"}},
			"validations":     []fields{{"expression": crdValidation(names), "reason": "Forbidden", "message": "Only the dedicated Chomage API definitions may be installed"}},
		}}),
		kubernetes.Resource(admission, "ValidatingAdmissionPolicyBinding", "", CRDInstaller, fields{"spec": fields{
			"policyName": CRDInstaller, "validationActions": []string{"Deny"},
		}}),
		kubernetes.Resource("v1", "ServiceAccount", intent.PlatformNamespace, CRDInstaller, fields{"automountServiceAccountToken": false}),
		kubernetes.Resource(rbac, "ClusterRole", "", CRDInstaller, fields{"rules": []fields{
			{"apiGroups": []string{group}, "resources": []string{"customresourcedefinitions"}, "verbs": []string{"create", "list", "watch"}},
			{"apiGroups": []string{group}, "resources": []string{"customresourcedefinitions"}, "resourceNames": names, "verbs": []string{"get", "patch", "update"}},
		}}),
		kubernetes.Resource(rbac, "ClusterRoleBinding", "", CRDInstaller, binding),
	}
}

// PreviousAPIScope renders the exact preceding scope of each changed grant.
// Never infer a previous scope from live rules.
func PreviousAPIScope(c intent.Config, o kubernetes.Object) (kubernetes.Object, string) {
	if o.Kind == "ValidatingAdmissionPolicy" && o.Metadata.Name == Operator {
		for _, previous := range operatorResources(resourceVerbs()) {
			if previous.Kind != o.Kind {
				continue
			}
			spec := previous.Fields["spec"].(kubernetes.Fields)
			checks := spec["validations"].([]kubernetes.Fields)
			checks[0]["expression"] = strings.Replace(checks[0]["expression"].(string), workloadTarget, dedicatedTarget, 1)
			spec["validations"] = checks[:1]
			return Owned(c, []kubernetes.Object{previous})[0], "spec"
		}
	}
	if o.Kind == "Role" && o.Metadata.Namespace == intent.DefaultSync && o.Metadata.Name == Updater {
		return Owned(c, []kubernetes.Object{updaterEditorRole(!c.Cluster.Updater.Platform)})[0], "rules"
	}
	// The former combined operator watched Permissions, wrote their status and
	// read grants. The platform sync could apply only the operator release in chomage-system.
	if o.Kind == "Role" {
		type fields = kubernetes.Fields
		var prior kubernetes.Object
		switch {
		case o.Metadata.Namespace == intent.DefaultSync && o.Metadata.Name == OperatorSync:
			prior = operatorSyncRole()
			rules := prior.Fields["rules"].([]fields)
			prior.Fields["rules"] = []fields{rules[0], {"apiGroups": []string{"rbac.authorization.k8s.io"}, "resources": []string{"roles", "rolebindings"}, "verbs": []string{"get"}}, rules[1]}
		case o.Metadata.Namespace == intent.DefaultWorkloads && o.Metadata.Name == Operator:
			prior = operatorRole()
			rules := prior.Fields["rules"].([]fields)
			rules[0]["resources"] = []string{"applications", "clusters", "machines", "registries", "permissions"}
			rules[1]["resources"] = []string{"applications/status", "permissions/status"}
		case o.Metadata.Namespace == intent.OperatorNamespace && o.Metadata.Name == intent.PlatformSource:
			prior = platformRole(intent.OperatorNamespace, []string{Operator})
		}
		if prior.Kind != "" {
			return Owned(c, []kubernetes.Object{prior})[0], "rules"
		}
	}
	if o.Kind == "Role" && o.Metadata.Namespace == intent.DefaultWorkloads && o.Metadata.Name == Reconciler {
		resources := instanceResources()
		return Owned(c, []kubernetes.Object{instanceRole(c, resources[:len(resources)-1])})[0], "rules"
	}
	if o.Metadata.Name == CRDInstaller && (o.Kind == "ClusterRole" || o.Kind == "ValidatingAdmissionPolicy") {
		names := CRDNames()
		for _, previous := range Owned(c, crdResources(names[:len(names)-1])) {
			if previous.Kind == o.Kind {
				if o.Kind == "ClusterRole" {
					return previous, "rules"
				}
				return previous, "spec"
			}
		}
	}
	return kubernetes.Object{}, ""
}
