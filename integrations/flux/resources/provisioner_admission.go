package resources

import (
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const uuidPattern = "[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}"

const readySignal = `o.metadata.labels['chomage.dev/ready'].matches('^` + uuidPattern + `-[1-9][0-9]*$')`
const installerSignal = `('chomage.dev/ready' in o.metadata.labels
       ? ` + readySignal + `
       : o.metadata.labels['chomage.dev/provisioning'] in ['InstallerBindingConflict', 'ProvisioningConflict', 'ProvisioningDenied', 'ProvisioningUnconfirmed'])`

// Check both versions on UPDATE. A request cannot turn an unrelated object
// into an owned child, move it between application identities, or bypass the
// guard by using DELETE, where object is null.
const provisionerMetadata = `
variables.app.matches('^[a-z]([a-z0-9-]{0,46}[a-z0-9])?$') &&
[oldObject, object].all(o, o == null || (
  o.metadata.labels['` + OwnerLabel + `'] == '` + Provisioner + `' &&
  o.metadata.labels['` + ApplicationLabel + `'] == variables.app &&
  !has(o.metadata.ownerReferences) && !has(o.metadata.finalizers) &&
  !has(o.metadata.annotations) && !has(o.metadata.generateName) &&
  (request.kind.kind == 'Namespace' ||
   (o.metadata.labels['` + intent.ApplicationUIDLabel + `'] == variables.uid &&
    variables.uid.matches('^` + uuidPattern + `$') &&
    (size(o.metadata.labels) == 3 ||
     (variables.installer && size(o.metadata.labels) == 4 &&
      ` + installerSignal + `))))
))
`

// A Namespace is retained across deletions. Kubernetes may already have
// defaulted its metadata.name label and namespace finalizer during admission.
const provisionerNamespace = `
request.kind.kind != 'Namespace' || (
  request.operation == 'CREATE' && object.metadata.name == variables.target &&
  object.metadata.labels['pod-security.kubernetes.io/enforce'] == 'restricted' &&
  object.metadata.labels['pod-security.kubernetes.io/audit'] == 'restricted' &&
  (size(object.metadata.labels) == 4 ||
   (size(object.metadata.labels) == 5 && 'kubernetes.io/metadata.name' in object.metadata.labels && object.metadata.labels['kubernetes.io/metadata.name'] == variables.target)) &&
  (!has(object.spec) || !has(object.spec.finalizers) || object.spec.finalizers == ['kubernetes'])
)
`

const provisionerBinding = `
request.kind.kind != 'RoleBinding' || (
  request.operation != 'UPDATE' &&
  variables.item.metadata.name == '` + ApplicationInstaller + `' &&
  variables.item.roleRef.apiGroup == 'rbac.authorization.k8s.io' &&
  variables.item.roleRef.kind == 'ClusterRole' &&
  variables.item.roleRef.name == '` + ApplicationInstallerRole + `' &&
  size(variables.item.subjects) == 1 &&
  variables.item.subjects[0].kind == 'ServiceAccount' &&
  variables.item.subjects[0].name == variables.target &&
  variables.item.subjects[0].namespace == variables.declarations
)
`

const provisionerSecret = `
request.kind.kind != 'Secret' ||
[oldObject, object].all(o, o == null || (
  o.metadata.name == '` + intent.ApplicationPullSecret + `' &&
  o.type == 'kubernetes.io/dockerconfigjson' &&
  size(o.data) == 1 && '.dockerconfigjson' in o.data &&
  !has(o.stringData) && (!has(o.immutable) || !o.immutable)
))
`

func provisionerAdmission(apps string) []kubernetes.Object {
	type fields = kubernetes.Fields
	const admission = "admissionregistration.k8s.io/v1"
	const principal = "system:serviceaccount:" + intent.OperatorNamespace + ":" + Provisioner
	// A labeled namespace dry-run lets bootstrap verify enforcement before
	// binding the provisioner. Exercise both admission outcomes.
	const probe = `has(request.dryRun) && request.dryRun == true && request.operation == 'CREATE' &&
request.kind.kind == 'Namespace' && object.metadata.name.startsWith('` + intent.ApplicationPrefix + `probe-') &&
has(object.metadata.labels) && '` + OwnerLabel + `' in object.metadata.labels &&
object.metadata.labels['` + OwnerLabel + `'] == '` + Provisioner + `'`
	operations := []string{"CREATE", "UPDATE", "DELETE"}
	variables := []fields{
		{"name": "item", "expression": "request.operation == 'DELETE' ? oldObject : object"},
		{"name": "app", "expression": "variables.item.metadata.labels['" + ApplicationLabel + "']"},
		{"name": "uid", "expression": "request.kind.kind == 'Namespace' ? '' : variables.item.metadata.labels['" + intent.ApplicationUIDLabel + "']"},
		{"name": "declarations", "expression": "'" + apps + "'"},
		{"name": "target", "expression": "'" + intent.ApplicationPrefix + "' + variables.app"},
		{"name": "installer", "expression": "request.kind.kind == 'ServiceAccount' && request.namespace == variables.declarations"},
	}
	placement := `
request.kind.kind == 'Namespace' || variables.installer || (
  request.namespace == variables.target &&
  namespaceObject.metadata.labels['` + OwnerLabel + `'] == '` + Provisioner + `' &&
  namespaceObject.metadata.labels['` + ApplicationLabel + `'] == variables.app &&
  namespaceObject.metadata.labels['pod-security.kubernetes.io/enforce'] == 'restricted'
)
`
	account := `
request.kind.kind != 'ServiceAccount' ||
[oldObject, object].all(o, o == null || (
  o.automountServiceAccountToken == false && !has(o.secrets) &&
  (variables.installer
    ? o.metadata.name == variables.target && !has(o.imagePullSecrets)
    : o.metadata.name == '` + intent.ApplicationPrefix + `' + variables.uid &&
      (!has(o.imagePullSecrets) ||
       (size(o.imagePullSecrets) == 1 && o.imagePullSecrets[0].name == '` + intent.ApplicationPullSecret + `')))
))
`
	validate := func(expr, message string) fields {
		return fields{"expression": expr, "message": message, "reason": "Forbidden"}
	}
	return []kubernetes.Object{
		kubernetes.Resource(admission, "ValidatingAdmissionPolicy", "", Provisioner, fields{"spec": fields{
			"failurePolicy": "Fail",
			"matchConstraints": fields{
				"matchPolicy": "Equivalent", "objectSelector": fields{}, "namespaceSelector": fields{},
				"resourceRules": []fields{
					{"apiGroups": []string{""}, "apiVersions": []string{"v1"}, "resources": []string{"namespaces", "serviceaccounts", "secrets"}, "operations": operations, "scope": "*"},
					{"apiGroups": []string{"rbac.authorization.k8s.io"}, "apiVersions": []string{"v1"}, "resources": []string{"rolebindings"}, "operations": operations, "scope": "Namespaced"},
				},
			},
			"matchConditions": []fields{{"name": "provisioner", "expression": "request.userInfo.username == '" + principal + "' || (" + probe + ")"}},
			"variables":       variables,
			"validations": []fields{
				validate(provisionerMetadata, "Expected an exclusively owned application resource"),
				validate(provisionerNamespace, "Only restricted application namespaces may be created"),
				validate(placement, "The resource must belong to its own application namespace"),
				validate(account, "Only the application runtime and installer identities may be managed"),
				validate(provisionerSecret, "Only the dedicated application registry login may be managed"),
				validate(provisionerBinding, "Only the designated application installer may receive the installer role"),
			},
		}}),
		kubernetes.Resource(admission, "ValidatingAdmissionPolicyBinding", "", Provisioner, fields{"spec": fields{
			"policyName": Provisioner, "validationActions": []string{"Deny"},
		}}),
	}
}
