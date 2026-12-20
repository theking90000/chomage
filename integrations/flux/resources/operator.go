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

// A release cannot select a different application's installer, workload or
// Helm storage namespace, even if its controller sends a malformed request.
const localApplication = `
object.metadata.name != '` + intent.PlatformName + `' &&
object.spec.releaseName == object.metadata.name &&
object.spec.serviceAccountName == '` + intent.ApplicationPrefix + `' + object.metadata.name &&
object.spec.targetNamespace == object.spec.serviceAccountName &&
object.spec.storageNamespace == object.spec.serviceAccountName &&
!has(object.spec.kubeConfig) && !has(object.spec.chartRef) &&
object.spec.chart.spec.sourceRef.kind == 'HelmRepository' &&
!has(object.spec.chart.spec.sourceRef.namespace) &&
!has(object.spec.chart.spec.serviceAccountName)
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
			"matchConstraints": fields{
				"matchPolicy": "Equivalent", "objectSelector": fields{}, "namespaceSelector": fields{},
				"resourceRules": []fields{{
					"apiGroups": []string{"helm.toolkit.fluxcd.io"}, "apiVersions": []string{"v2"}, "resources": []string{"helmreleases"},
					"operations": []string{"CREATE", "UPDATE"}, "scope": "Namespaced",
				}},
			},
			"matchConditions": []fields{{"name": "operator", "expression": "request.userInfo.username == 'system:serviceaccount:" + ns + ":" + Operator + "'"}},
			"validations":     []fields{{"expression": "request.namespace == '" + apps + "' && " + localApplication, "reason": "Forbidden", "message": "Application releases must use their own installer and target namespace with a local chart source"}},
		}}),
		kubernetes.Resource(admission, "ValidatingAdmissionPolicyBinding", "", Operator, fields{"spec": fields{
			"policyName": Operator, "validationActions": []string{"Deny"},
		}}),
		kubernetes.Resource("v1", "ServiceAccount", ns, Operator, fields{"automountServiceAccountToken": true}),
		kubernetes.Resource(group+"/v1", "Role", apps, Operator, fields{"rules": []fields{
			{"apiGroups": []string{"chomage.dev"}, "resources": []string{"applications", "clusters", "machines", "registries", "permissions"}, "verbs": read},
			{"apiGroups": []string{"chomage.dev"}, "resources": []string{"applications/status", "permissions/status"}, "verbs": []string{"update"}},
			{"apiGroups": []string{""}, "resources": []string{"serviceaccounts"}, "verbs": read},
			{"apiGroups": []string{"helm.toolkit.fluxcd.io"}, "resources": []string{"helmreleases"}, "verbs": []string{"get", "list", "watch", "create", "update"}},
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
