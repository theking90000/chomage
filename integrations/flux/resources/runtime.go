package resources

import (
	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	RuntimeGrantPrefix = "chomage-runtime-"
	RuntimeGuard       = "chomage-runtime"
	RuntimeLabel       = "chomage.dev/runtime-grant"
)

// RuntimePolicies bind extra reads to the selected release. A HelmRelease upgrade can put different code behind the same ServiceAccount.
// Bootstrap creates the Role before the binding and deletes it only after
// withdrawal. With no Role, ordinary releases are unaffected. Status and
// finalizer updates and uninstalls remain possible.
func RuntimePolicies(instance string) []kubernetes.Object {
	type fields = kubernetes.Fields
	const admission = "admissionregistration.k8s.io/v1"
	return []kubernetes.Object{
		kubernetes.Resource(admission, "ValidatingAdmissionPolicy", "", RuntimeGuard, fields{"spec": fields{
			"failurePolicy": "Fail",
			"paramKind":     fields{"apiVersion": accessAPI, "kind": "Role"},
			"matchConstraints": fields{"matchPolicy": "Equivalent", "objectSelector": fields{}, "namespaceSelector": fields{},
				"resourceRules": []fields{{"apiGroups": []string{"helm.toolkit.fluxcd.io"}, "apiVersions": []string{"v2"}, "resources": []string{"helmreleases"}, "operations": []string{"CREATE", "UPDATE"}, "scope": "Namespaced"}}},
			"matchConditions": []fields{{"name": "applications", "expression": "request.namespace == '" + coreapi.DefaultWorkloads + "'"}},
			"validations":     []fields{{"expression": runtimeReleaseGuard, "reason": "Forbidden", "message": "Run chomage to withdraw approved runtime access before changing this release"}},
		}}),
		kubernetes.Resource(admission, "ValidatingAdmissionPolicyBinding", "", RuntimeGuard, fields{"spec": fields{
			"policyName": RuntimeGuard, "validationActions": []string{"Deny"},
			"paramRef": fields{"namespace": coreapi.DefaultWorkloads, "parameterNotFoundAction": "Allow",
				"selector": fields{"matchLabels": fields{OwnerLabel: Owner, InstanceLabel: instance, RuntimeLabel: "true"}}},
		}}),
	}
}

const runtimeReleaseGuard = `params.metadata.name != '` + RuntimeGrantPrefix + `' + object.metadata.name ||
 (oldObject != null && oldObject.spec == object.spec &&
  oldObject.metadata.ownerReferences == object.metadata.ownerReferences)`
