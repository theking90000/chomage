package resources

import (
	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	ReadPrefix         = coreapi.ReadPrefix
	RuntimeGrantPrefix = "chomage-runtime-"
	RuntimeGuard       = "chomage-runtime"
	RuntimeLabel       = coreapi.RuntimeLabel
)

// RuntimePolicies bind extra reads to the selected release. A HelmRelease upgrade can put different code behind the same ServiceAccount.
// Bootstrap creates the Role before the binding and deletes it only after
// withdrawal. With no Role, ordinary releases are unaffected. Status and
// finalizer updates and uninstalls remain possible.
func RuntimePolicies(instance string) []kubernetes.Object {
	return releaseGuard(RuntimeGuard, runtimeReleaseGuard, "Run chomage to withdraw approved runtime access before changing this release", kubernetes.Fields{OwnerLabel: Owner, InstanceLabel: instance, RuntimeLabel: "true"})
}

func delegatedPolicies(instance string) []kubernetes.Object {
	return releaseGuard("chomage-delegated-reads", delegatedReleaseGuard, "Waiting for the access controller to withdraw previous runtime reads", kubernetes.Fields{OwnerLabel: coreapi.WorkloadOwner, InstanceLabel: instance, RuntimeLabel: "true"})
}

func releaseGuard(name, expression, message string, labels kubernetes.Fields) []kubernetes.Object {
	type fields = kubernetes.Fields
	const admission = "admissionregistration.k8s.io/v1"
	return []kubernetes.Object{
		kubernetes.Resource(admission, "ValidatingAdmissionPolicy", "", name, fields{"spec": fields{
			"failurePolicy": "Fail",
			"paramKind":     fields{"apiVersion": accessAPI, "kind": "Role"},
			"matchConstraints": fields{"matchPolicy": "Equivalent", "objectSelector": fields{}, "namespaceSelector": fields{},
				"resourceRules": []fields{{"apiGroups": []string{"helm.toolkit.fluxcd.io"}, "apiVersions": []string{"v2"}, "resources": []string{"helmreleases"}, "operations": []string{"CREATE", "UPDATE"}, "scope": "Namespaced"}}},
			"matchConditions": []fields{{"name": "applications", "expression": "request.namespace == '" + coreapi.DefaultWorkloads + "'"}},
			"validations":     []fields{{"expression": expression, "reason": "Forbidden", "message": message}},
		}}),
		kubernetes.Resource(admission, "ValidatingAdmissionPolicyBinding", "", name, fields{"spec": fields{
			"policyName": name, "validationActions": []string{"Deny"},
			"paramRef": fields{"namespace": coreapi.DefaultWorkloads, "parameterNotFoundAction": "Allow",
				"selector": fields{"matchLabels": labels}},
		}}),
	}
}

const runtimeReleaseGuard = `params.metadata.name != '` + RuntimeGrantPrefix + unchangedRelease
const delegatedReleaseGuard = `params.metadata.name != '` + ReadPrefix + unchangedRelease
const unchangedRelease = `' + object.metadata.name ||
 (oldObject != null && oldObject.spec == object.spec &&
  oldObject.metadata.ownerReferences == object.metadata.ownerReferences)`
