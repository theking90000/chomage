package resources

import (
	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	Operator          = coreapi.OperatorName
	OperatorSync      = "chomage-operator-sync"
	OperatorInstaller = "chomage-operator-install"
)

// Each installer is bound in exactly one workload namespace.
// Isolated editor clients retain a dedicated installer.
const dedicatedTarget = `object.spec.serviceAccountName == '` + coreapi.ApplicationPrefix + `' + object.metadata.name`
const workloadTarget = `(` + dedicatedTarget + ` ||
 object.spec.serviceAccountName.matches('^` + coreapi.WorkloadPrefix + `[a-z]([a-z0-9-]{0,46}[a-z0-9])?$'))`
const localApplication = `
object.metadata.name != '` + coreapi.PlatformName + `' &&
object.spec.releaseName == object.metadata.name &&
` + workloadTarget + ` &&
object.spec.targetNamespace == object.spec.serviceAccountName &&
object.spec.storageNamespace == object.spec.serviceAccountName &&
!has(object.spec.kubeConfig) && !has(object.spec.chartRef) &&
object.spec.chart.kind == 'OCIRepository' &&
!has(variables.source.provider) && !has(variables.source.layerSelector) && !has(variables.source.ignore) &&
` + trustedSource

const trustedSource = `
!has(variables.source.serviceAccountName) && !has(variables.source.insecure) &&
!has(variables.source.proxySecretRef) &&
!has(variables.source.certSecretRef) && !has(variables.source.verify) &&
!has(variables.source.suspend) && !has(variables.source.sourceRef) &&
!has(variables.source.ref.semver) && !has(variables.source.ref.semverFilter) &&
(has(variables.source.ref.digest)
 ? !has(variables.source.ref.tag) && variables.source.ref.digest.matches('^sha256:[a-f0-9]{64}$')
 : variables.source.ref.tag.matches('^[0-9]+[.][0-9]+[.][0-9]+(-[0-9a-zA-Z.-]+)?$')) &&
variables.source.url.startsWith('oci://' + params.data[variables.registry] + '/') &&
variables.source.url.matches('^oci://[a-z0-9.-]+(:[0-9]+)?(/[a-z0-9]+([._-]+[a-z0-9]+)*)+$') &&
(params.data[variables.registry + '.credential'] == ''
 ? !has(variables.source.secretRef)
 : variables.source.secretRef.name == '` + RegistrySecret + `-' + variables.registry)
`

// A release that holds a delegated provider's runtime identity cannot be
// redirected to another package or drop the binding during revocation.
const publisherRelease = `
(!('chomage.dev/api-publisher' in object.spec.chart.metadata.labels) ||
 (params.data[object.spec.chart.metadata.labels['chomage.dev/api-publisher']+'.registry'] == variables.registry &&
  params.data[object.spec.chart.metadata.labels['chomage.dev/api-publisher']+'.url'] == variables.source.url)) &&
(oldObject == null ||
 (!('chomage.dev/api-publisher' in oldObject.spec.chart.metadata.labels) &&
  !('chomage.dev/api-publisher' in object.spec.chart.metadata.labels)) ||
 (oldObject.spec.chart.metadata.labels == object.spec.chart.metadata.labels &&
  oldObject.spec.chart.spec.url == variables.source.url &&
  oldObject.metadata.ownerReferences == object.metadata.ownerReferences))`

// The chart owns only controller Deployments. Neither the Helm installer nor the
// runtime account can modify the bootstrap-owned roles and bindings.
func operatorResources(_ instance.Config) []kubernetes.Object {
	verbs := resourceVerbs()
	type fields = kubernetes.Fields
	const ns = coreapi.OperatorNamespace
	const group = "rbac.authorization.k8s.io"
	const admission = "admissionregistration.k8s.io/v1"
	const apps = coreapi.DefaultWorkloads
	read := []string{"get", "list", "watch"}
	return []kubernetes.Object{
		kubernetes.Resource(admission, "ValidatingAdmissionPolicy", "", Operator, fields{"spec": fields{
			"failurePolicy": "Fail",
			"paramKind":     fields{"apiVersion": "v1", "kind": "ConfigMap"},
			"variables": []fields{
				{"name": "registry", "expression": "object.spec.chart.metadata.labels['" + coreapi.RegistryLabel + "']"},
				{"name": "source", "expression": "object.spec.chart.spec"},
			},
			"matchConstraints": fields{
				"matchPolicy": "Equivalent", "objectSelector": fields{}, "namespaceSelector": fields{},
				"resourceRules": []fields{{
					"apiGroups": []string{"helm.toolkit.fluxcd.io"}, "apiVersions": []string{"v2"}, "resources": []string{"helmreleases"},
					"operations": []string{"CREATE", "UPDATE"}, "scope": "Namespaced",
				}},
			},
			"matchConditions": []fields{{"name": "operator", "expression": "request.userInfo.username == 'system:serviceaccount:" + ns + ":" + Operator + "'"}},
			"validations": []fields{
				{"expression": "request.namespace == '" + apps + "' && " + localApplication, "reason": "Forbidden", "message": "Application releases must use their own installer and target namespace with a local chart source"},
				{"expression": "oldObject == null || (oldObject.spec.targetNamespace == object.spec.targetNamespace && oldObject.spec.storageNamespace == object.spec.storageNamespace && oldObject.spec.serviceAccountName == object.spec.serviceAccountName)", "reason": "Forbidden", "message": "Changing the destination would uninstall the release"},
				{"expression": publisherRelease, "reason": "Forbidden", "message": "A delegated publisher requires its own approved package and Application identity"},
			},
		}}),
		kubernetes.Resource(admission, "ValidatingAdmissionPolicyBinding", "", Operator, fields{"spec": fields{
			"policyName": Operator, "validationActions": []string{"Deny"},
			"paramRef": fields{"name": coreapi.RegistryApprovals, "namespace": apps, "parameterNotFoundAction": "Deny"},
		}}),
		kubernetes.Resource("v1", "ServiceAccount", ns, Operator, fields{"automountServiceAccountToken": true}),
		operatorRole(),
		controllerBinding(apps, Operator, Operator),
		kubernetes.Resource(group+"/v1", "Role", apps, Operator+"-reads", fields{"rules": []fields{
			{"apiGroups": []string{group}, "resources": []string{"roles", "rolebindings"}, "verbs": []string{"get"}},
		}}),
		controllerBinding(apps, Operator+"-reads", Operator),
		operatorSyncRole(),
		controllerBinding(coreapi.DefaultSync, OperatorSync, Operator),
		kubernetes.Resource("v1", "ServiceAccount", ns, OperatorInstaller, fields{"automountServiceAccountToken": false}),
		kubernetes.Resource(group+"/v1", "Role", ns, OperatorInstaller, fields{"rules": []fields{
			{"apiGroups": []string{""}, "resources": []string{"secrets"}, "verbs": verbs},
			{"apiGroups": []string{"apps"}, "resources": []string{"deployments"}, "verbs": verbs},
			{"apiGroups": []string{"apps"}, "resources": []string{"replicasets"}, "verbs": read},
			{"apiGroups": []string{""}, "resources": []string{"pods", "events"}, "verbs": read},
		}}),
		controllerBinding(ns, OperatorInstaller, OperatorInstaller),
	}
}

func operatorRole() kubernetes.Object {
	type fields = kubernetes.Fields
	read := []string{"get", "list", "watch"}
	return kubernetes.Resource("rbac.authorization.k8s.io/v1", "Role", coreapi.DefaultWorkloads, Operator, fields{"rules": []fields{
		{"apiGroups": []string{coreapi.Group}, "resources": []string{"applications", "clusters", "machines", "registries"}, "verbs": read},
		{"apiGroups": []string{coreapi.Group}, "resources": []string{"applications/status"}, "verbs": []string{"update"}},
		{"apiGroups": []string{""}, "resources": []string{"serviceaccounts"}, "verbs": read},
		{"apiGroups": []string{"helm.toolkit.fluxcd.io"}, "resources": []string{"helmreleases"}, "verbs": []string{"get", "list", "watch", "create", "update"}},
		{"apiGroups": []string{"source.toolkit.fluxcd.io"}, "resources": []string{"ocirepositories"}, "verbs": []string{"get", "create", "update"}},
		{"apiGroups": []string{"kustomize.toolkit.fluxcd.io"}, "resources": []string{"kustomizations"}, "verbs": []string{"get", "create", "update"}},
		registryApprovalRule(),
	}})
}

func operatorSyncRole() kubernetes.Object {
	type fields = kubernetes.Fields
	return kubernetes.Resource("rbac.authorization.k8s.io/v1", "Role", coreapi.DefaultSync, OperatorSync, fields{"rules": []fields{
		{"apiGroups": []string{"kustomize.toolkit.fluxcd.io"}, "resources": []string{"kustomizations"}, "resourceNames": []string{Binding, coreapi.CRDSource, coreapi.PlatformSource}, "verbs": []string{"get"}},
		{"apiGroups": []string{"source.toolkit.fluxcd.io"}, "resources": []string{"ocirepositories"}, "resourceNames": []string{coreapi.PlatformSource}, "verbs": []string{"get"}},
	}})
}

func controllerBinding(space, role, account string) kubernetes.Object {
	type fields = kubernetes.Fields
	return kubernetes.Resource("rbac.authorization.k8s.io/v1", "RoleBinding", space, role, fields{
		"roleRef":  fields{"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": role},
		"subjects": []fields{{"kind": "ServiceAccount", "name": account, "namespace": coreapi.OperatorNamespace}},
	})
}
