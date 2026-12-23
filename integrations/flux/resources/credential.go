package resources

import (
	"crypto/sha256"
	"fmt"

	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	CredentialLabel    = "chomage.dev/credential-key"
	CredentialGuard    = "chomage-credential"
	CredentialConsumer = "consumer"
	CredentialGate     = "chomage.dev/credential-approved"
)

// A stable namespace per Key excludes all Helm installers. Bootstrap
// retains the empty namespace after withdrawal, just like a workload space.
func CredentialNamespace(name string) kubernetes.Object {
	sum := sha256.Sum256([]byte(name))
	o := namespace(fmt.Sprintf("chomage-key-%x", sum[:16]))
	o.Metadata.Labels[CredentialLabel] = name
	return o
}

// The bootstrap client is the installation admin issued by talosconfig.
// A controller must not be able to cause a Pod to mount the credential, even
// indirectly via a Job. Scheduling and kubelet status use other subresources.
const credentialAdmission = `
request.userInfo.username=='admin' && (!has(request.subResource) || request.subResource=='') &&
'system:masters' in request.userInfo.groups &&
((request.operation=='CREATE' && request.resource.resource=='secrets' && object.metadata.name.startsWith('payload-') &&
  object.type=='Opaque' && object.immutable) ||
 (request.resource.resource=='pods' && object.metadata.name=='consumer' &&
  !has(object.spec.nodeName) &&
  ((request.operation=='CREATE' && has(object.spec.schedulingGates) && size(object.spec.schedulingGates)==1 &&
      object.spec.schedulingGates[0].name=='chomage.dev/credential-approved') ||
   (request.operation=='UPDATE' && !has(object.spec.schedulingGates) &&
      has(oldObject.spec.schedulingGates) && size(oldObject.spec.schedulingGates)==1 && oldObject.spec.schedulingGates[0].name=='chomage.dev/credential-approved' &&
      object.spec.containers==oldObject.spec.containers && object.spec.volumes==oldObject.spec.volumes)) &&
  object.spec.serviceAccountName=='default' && object.spec.automountServiceAccountToken==false &&
  size(object.spec.containers)==1 && size(object.spec.volumes)==1 &&
  !has(object.spec.initContainers) && !has(object.spec.ephemeralContainers) &&
  object.spec.containers[0].name=='consumer' &&
  object.spec.containers[0].image.matches('^.+@sha256:[a-f0-9]{64}$') &&
  !has(object.spec.containers[0].command) && !has(object.spec.containers[0].args) &&
  !has(object.spec.containers[0].env) && !has(object.spec.containers[0].envFrom) &&
  !has(object.spec.containers[0].lifecycle) &&
  size(object.spec.containers[0].volumeMounts)==1 &&
  object.spec.containers[0].volumeMounts[0].readOnly &&
  object.spec.volumes[0].secret.secretName.startsWith('payload-')))`

func CredentialPolicies(instance string) []kubernetes.Object {
	type fields = kubernetes.Fields
	const api = "admissionregistration.k8s.io/v1"
	return []kubernetes.Object{
		kubernetes.Resource(api, "ValidatingAdmissionPolicy", "", CredentialGuard, fields{"spec": fields{
			"failurePolicy": "Fail",
			"matchConstraints": fields{"matchPolicy": "Equivalent", "objectSelector": fields{},
				"namespaceSelector": fields{"matchLabels": fields{OwnerLabel: Owner, InstanceLabel: instance},
					"matchExpressions": []fields{{"key": CredentialLabel, "operator": "Exists"}}},
				"resourceRules": []fields{{"apiGroups": []string{""}, "apiVersions": []string{"v1"}, "resources": []string{"pods", "pods/ephemeralcontainers", "pods/resize", "pods/dynamic", "pods/exec", "pods/attach", "pods/portforward", "pods/proxy", "secrets"}, "operations": []string{"CREATE", "UPDATE", "CONNECT"}, "scope": "Namespaced"}}},
			"validations": []fields{{"expression": credentialAdmission, "reason": "Forbidden", "message": "Only bootstrap can provision the isolated credential consumer"}},
		}}),
		kubernetes.Resource(api, "ValidatingAdmissionPolicyBinding", "", CredentialGuard, fields{"spec": fields{
			"policyName": CredentialGuard, "validationActions": []string{"Deny"},
		}}),
	}
}
