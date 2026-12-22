package resources

import (
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func extensionResources(c intent.Config) []kubernetes.Object {
	type fields = kubernetes.Fields
	const api = "rbac.authorization.k8s.io/v1"
	const apps = intent.DefaultWorkloads
	const name = catalog.Controller
	const admission = "admissionregistration.k8s.io/v1"
	const sa = "system:serviceaccount:" + intent.OperatorNamespace + ":" + name
	approved := fields{"_instance": c.Cluster.Trust.SystemUID}
	for id, a := range c.Applications {
		if path, ok := c.PackagePath(a.Package); ok && id != intent.PlatformName {
			approved[id] = path
		}
	}
	local := registryReadRules(c, []fields{
		{"apiGroups": []string{intent.CoreGroup}, "resources": []string{"applications"}, "verbs": []string{"get", "list"}},
		{"apiGroups": []string{intent.CoreGroup}, "resources": []string{"registries"}, "verbs": []string{"get"}},
		{"apiGroups": []string{"helm.toolkit.fluxcd.io"}, "resources": []string{"helmreleases"}, "verbs": []string{"get"}},
		{"apiGroups": []string{""}, "resources": []string{"configmaps"}, "resourceNames": []string{catalog.Approvals}, "verbs": []string{"get"}},
		{"apiGroups": []string{""}, "resources": []string{"configmaps"}, "resourceNames": []string{catalog.Observations}, "verbs": []string{"get", "patch"}},
	})
	return []kubernetes.Object{
		kubernetes.Resource("v1", "ConfigMap", apps, catalog.Approvals, fields{"data": approved}),
		kubernetes.Resource("v1", "ConfigMap", apps, catalog.Observations, nil),
		kubernetes.Resource("v1", "ServiceAccount", intent.OperatorNamespace, name, fields{"automountServiceAccountToken": true}),
		kubernetes.Resource(api, "Role", apps, name, fields{"rules": local}),
		controllerBinding(apps, name, name),
		kubernetes.Resource(admission, "ValidatingAdmissionPolicy", "", name, fields{"spec": fields{
			"failurePolicy": "Fail", "paramKind": fields{"apiVersion": "v1", "kind": "ConfigMap"},
			"matchConstraints": fields{"matchPolicy": "Equivalent", "objectSelector": fields{}, "namespaceSelector": fields{},
				"resourceRules": []fields{{"apiGroups": []string{"apiextensions.k8s.io"}, "apiVersions": []string{"v1"}, "resources": []string{"customresourcedefinitions"}, "operations": []string{"CREATE", "UPDATE"}, "scope": "Cluster"}}},
			"matchConditions": []fields{{"name": "controller", "expression": "request.userInfo.username == '" + sa + "'"}},
			"validations":     []fields{{"expression": extensionValidation, "reason": "Forbidden", "message": "Only approved Applications may provide namespaced external APIs"}},
		}}),
		kubernetes.Resource(admission, "ValidatingAdmissionPolicyBinding", "", name, fields{"spec": fields{
			"policyName": name, "validationActions": []string{"Deny"},
			"paramRef": fields{"name": catalog.Approvals, "namespace": apps, "parameterNotFoundAction": "Deny"},
		}}),
		kubernetes.Resource(api, "ClusterRole", "", name, fields{"rules": []fields{
			{"apiGroups": []string{"apiextensions.k8s.io"}, "resources": []string{"customresourcedefinitions"}, "verbs": []string{"list", "create", "update"}},
			{"apiGroups": []string{"apiregistration.k8s.io"}, "resources": []string{"apiservices"}, "verbs": []string{"list"}},
		}}),
		kubernetes.Resource(api, "ClusterRoleBinding", "", name, fields{
			"roleRef":  fields{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": name},
			"subjects": []fields{{"kind": "ServiceAccount", "name": name, "namespace": intent.OperatorNamespace}},
		}),
	}
}

// Kubernetes restricts which object metadata is available to CRD CEL rules.
// Admission policies see the full request, including the previous object's labels.
const externalGroupPattern = `'^(.*[.])?(chomage[.]dev|k8s[.]io|kubernetes[.]io|fluxcd[.]io|x-k8s[.]io)$'`
const extensionValidation = `
object.spec.group.contains('.') && !object.spec.group.matches(` + externalGroupPattern + `) &&
object.spec.scope == 'Namespaced' && size(object.spec.versions) == 1 &&
object.spec.versions[0].served && object.spec.versions[0].storage &&
(!has(object.spec.conversion) || object.spec.conversion.strategy == 'None') &&
object.metadata.labels['chomage.dev/owner'] == 'extensions' &&
object.metadata.labels['chomage.dev/instance'] == params.data['_instance'] &&
object.metadata.labels['chomage.dev/application'] != '_instance' &&
object.metadata.labels['chomage.dev/application'] in params.data &&
object.metadata.labels['chomage.dev/application-uid'] != '' &&
(!has(object.metadata.ownerReferences) || size(object.metadata.ownerReferences)==0) &&
(oldObject == null || (
 oldObject.metadata.labels == object.metadata.labels &&
 oldObject.spec.names == object.spec.names &&
 oldObject.spec.group == object.spec.group &&
 oldObject.spec.versions[0].name == object.spec.versions[0].name))`
