package resources

import (
	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const SelfUpdate = "chomage-operator-self-update"

// RBAC restricts the object. Admission restricts the fields, including new
// OCIRepository fields that a later Flux version might introduce.
const digestOnly = `
object.spec.ref.digest.matches('^sha256:[a-f0-9]{64}$') &&
size(object.spec) == size(oldObject.spec) &&
oldObject.spec.all(k, k == 'ref' || (k in object.spec && object.spec[k] == oldObject.spec[k])) &&
size(object.spec.ref) == 1 &&
object.metadata.labels == oldObject.metadata.labels &&
object.metadata.?annotations == oldObject.metadata.?annotations &&
object.metadata.?ownerReferences == oldObject.metadata.?ownerReferences &&
object.metadata.?finalizers == oldObject.metadata.?finalizers
`

func selfUpdateResources(enabled bool) []kubernetes.Object {
	type fields = kubernetes.Fields
	const ns = intent.PlatformNamespace
	const group = "rbac.authorization.k8s.io"
	const admission = "admissionregistration.k8s.io/v1"
	binding := fields{"roleRef": fields{"apiGroup": group, "kind": "Role", "name": SelfUpdate}}
	objects := []kubernetes.Object{
		kubernetes.Resource(group+"/v1", "Role", ns, SelfUpdate, fields{"rules": []fields{
			{"apiGroups": []string{"source.toolkit.fluxcd.io"}, "resources": []string{"ocirepositories"}, "resourceNames": []string{intent.PlatformSource}, "verbs": []string{"get", "patch"}},
		}}),
		kubernetes.Resource(group+"/v1", "RoleBinding", ns, SelfUpdate, binding),
	}
	// An empty subject list revokes the grant without deleting the Role.
	if !enabled {
		return objects
	}
	binding["subjects"] = []fields{{"kind": "ServiceAccount", "name": Operator, "namespace": coreapi.OperatorNamespace}}
	return append(objects,
		kubernetes.Resource(admission, "ValidatingAdmissionPolicy", "", SelfUpdate, fields{"spec": fields{
			"failurePolicy": "Fail",
			"matchConstraints": fields{
				"matchPolicy": "Equivalent", "objectSelector": fields{}, "namespaceSelector": fields{},
				"resourceRules": []fields{{
					"apiGroups": []string{"source.toolkit.fluxcd.io"}, "apiVersions": []string{"v1"}, "resources": []string{"ocirepositories"},
					"resourceNames": []string{intent.PlatformSource}, "operations": []string{"UPDATE"}, "scope": "Namespaced",
				}},
			},
			"matchConditions": []fields{
				{"name": "source", "expression": "request.namespace == '" + ns + "'"},
				{"name": "operator", "expression": "request.userInfo.username == 'system:serviceaccount:" + coreapi.OperatorNamespace + ":" + Operator + "' || (request.dryRun == true && object.spec.ref.digest == '" + ProbeDigest + "')"},
			},
			"validations": []fields{{"expression": digestOnly, "reason": "Invalid", "message": "Only the platform source digest may change"}},
		}}),
		kubernetes.Resource(admission, "ValidatingAdmissionPolicyBinding", "", SelfUpdate, fields{"spec": fields{
			"policyName": SelfUpdate, "validationActions": []string{"Deny"},
		}}),
	)
}

// Bootstrap uses this value only on dry-run requests before granting access.
const ProbeDigest = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
