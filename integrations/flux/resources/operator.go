package resources

import (
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	Operator          = intent.OperatorName
	NetworkController = "chomage-network"
	OperatorSync      = "chomage-operator-sync"
	OperatorInstaller = "chomage-operator-install"
)

// A shared installer is bound in exactly one bootstrap-owned workload
// namespace. Isolated editor clients retain a dedicated installer.
const dedicatedTarget = `object.spec.serviceAccountName == '` + intent.ApplicationPrefix + `' + object.metadata.name`
const workloadTarget = `(` + dedicatedTarget + ` ||
 object.spec.serviceAccountName.matches('^` + intent.WorkloadPrefix + `[a-z]([a-z0-9-]{0,46}[a-z0-9])?$'))`
const localApplication = `
object.metadata.name != '` + intent.PlatformName + `' &&
object.spec.releaseName == object.metadata.name &&
` + workloadTarget + ` &&
object.spec.targetNamespace == object.spec.serviceAccountName &&
object.spec.storageNamespace == object.spec.serviceAccountName &&
!has(object.spec.kubeConfig) && !has(object.spec.chartRef) &&
object.spec.chart.kind == 'OCIRepository' &&
!has(variables.source.serviceAccountName) && !has(variables.source.insecure) &&
!has(variables.source.provider) && !has(variables.source.proxySecretRef) &&
!has(variables.source.certSecretRef) && !has(variables.source.verify) &&
!has(variables.source.layerSelector) && !has(variables.source.ignore) &&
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

// The chart owns only controller Deployments. Neither the Helm installer nor the
// runtime account can modify the bootstrap-owned roles and bindings.
func operatorResources(verbs []string) []kubernetes.Object {
	type fields = kubernetes.Fields
	const ns = intent.OperatorNamespace
	const group = "rbac.authorization.k8s.io"
	const admission = "admissionregistration.k8s.io/v1"
	const apps = intent.DefaultWorkloads
	read := []string{"get", "list", "watch"}
	binding := func(space, role, account string) kubernetes.Object {
		return kubernetes.Resource(group+"/v1", "RoleBinding", space, role, fields{
			"roleRef":  fields{"apiGroup": group, "kind": "Role", "name": role},
			"subjects": []fields{{"kind": "ServiceAccount", "name": account, "namespace": ns}},
		})
	}
	return []kubernetes.Object{
		kubernetes.Resource(admission, "ValidatingAdmissionPolicy", "", Operator, fields{"spec": fields{
			"failurePolicy": "Fail",
			"paramKind":     fields{"apiVersion": "v1", "kind": "ConfigMap"},
			"variables": []fields{
				{"name": "registry", "expression": "object.spec.chart.metadata.labels['" + intent.RegistryLabel + "']"},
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
			},
		}}),
		kubernetes.Resource(admission, "ValidatingAdmissionPolicyBinding", "", Operator, fields{"spec": fields{
			"policyName": Operator, "validationActions": []string{"Deny"},
			"paramRef": fields{"name": intent.RegistryApprovals, "namespace": apps, "parameterNotFoundAction": "Deny"},
		}}),
		kubernetes.Resource("v1", "ServiceAccount", ns, Operator, fields{"automountServiceAccountToken": true}),
		kubernetes.Resource(group+"/v1", "Role", apps, Operator, fields{"rules": []fields{
			{"apiGroups": []string{"chomage.dev"}, "resources": []string{"applications", "clusters", "machines", "registries", "permissions"}, "verbs": read},
			{"apiGroups": []string{"chomage.dev"}, "resources": []string{"applications/status", "permissions/status"}, "verbs": []string{"update"}},
			{"apiGroups": []string{""}, "resources": []string{"serviceaccounts"}, "verbs": read},
			{"apiGroups": []string{"helm.toolkit.fluxcd.io"}, "resources": []string{"helmreleases"}, "verbs": []string{"get", "list", "watch", "create", "update"}},
			registryApprovalRule(),
		}}),
		binding(apps, Operator, Operator),
		operatorSyncRole(true),
		binding(intent.DefaultSync, OperatorSync, Operator),
		kubernetes.Resource("v1", "ServiceAccount", ns, NetworkController, fields{"automountServiceAccountToken": true}),
		kubernetes.Resource(group+"/v1", "Role", apps, NetworkController, fields{"rules": []fields{
			{"apiGroups": []string{"chomage.dev"}, "resources": []string{"networks", "networkmembers", "machines", "keys", "clusters", "clustermembers"}, "verbs": read},
			{"apiGroups": []string{"chomage.dev"}, "resources": []string{"networks/status"}, "verbs": []string{"update"}},
		}}),
		binding(apps, NetworkController, NetworkController),
		kubernetes.Resource("v1", "ServiceAccount", ns, OperatorInstaller, fields{"automountServiceAccountToken": false}),
		kubernetes.Resource(group+"/v1", "Role", ns, OperatorInstaller, fields{"rules": []fields{
			{"apiGroups": []string{""}, "resources": []string{"secrets"}, "verbs": verbs},
			{"apiGroups": []string{"apps"}, "resources": []string{"deployments"}, "verbs": verbs},
			{"apiGroups": []string{"apps"}, "resources": []string{"replicasets"}, "verbs": read},
			{"apiGroups": []string{""}, "resources": []string{"pods", "events"}, "verbs": read},
		}}),
		binding(ns, OperatorInstaller, OperatorInstaller),
	}
}

func operatorSyncRole(platformReads bool) kubernetes.Object {
	type fields = kubernetes.Fields
	const group = "rbac.authorization.k8s.io"
	syncs := []string{Binding}
	if platformReads {
		syncs = append(syncs, intent.CRDSource, intent.PlatformSource)
	}
	rules := []fields{
		{"apiGroups": []string{"kustomize.toolkit.fluxcd.io"}, "resources": []string{"kustomizations"}, "resourceNames": syncs, "verbs": []string{"get"}},
		{"apiGroups": []string{group}, "resources": []string{"roles", "rolebindings"}, "verbs": []string{"get"}},
	}
	if platformReads {
		rules = append(rules, fields{"apiGroups": []string{"source.toolkit.fluxcd.io"}, "resources": []string{"ocirepositories"}, "resourceNames": []string{intent.PlatformSource}, "verbs": []string{"get"}})
	}
	return kubernetes.Resource(group+"/v1", "Role", intent.DefaultSync, OperatorSync, fields{"rules": rules})
}
