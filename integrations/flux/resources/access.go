package resources

import (
	"fmt"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const accessRBAC = "rbac.authorization.k8s.io"
const accessAPI = accessRBAC + "/v1"

// Neither consumer of the live catalog needs registry credentials.
func discoveryRules() []kubernetes.Fields {
	return []kubernetes.Fields{
		{"apiGroups": []string{coreapi.Group}, "resources": []string{"applications"}, "verbs": []string{"get", "list"}},
		{"apiGroups": []string{coreapi.Group}, "resources": []string{"registries"}, "verbs": []string{"get"}},
		{"apiGroups": []string{"helm.toolkit.fluxcd.io"}, "resources": []string{"helmreleases"}, "verbs": []string{"get"}},
		{"apiGroups": []string{"source.toolkit.fluxcd.io"}, "resources": []string{"ocirepositories"}, "verbs": []string{"get"}},
		{"apiGroups": []string{"kustomize.toolkit.fluxcd.io"}, "resources": []string{"kustomizations"}, "verbs": []string{"get"}},
		registryApprovalRule(),
	}
}

func clusterGrant(ns, account string, rules ...kubernetes.Fields) []kubernetes.Object {
	type fields = kubernetes.Fields
	return []kubernetes.Object{
		kubernetes.Resource(accessAPI, "ClusterRole", "", account, fields{"rules": rules}),
		kubernetes.Resource(accessAPI, "ClusterRoleBinding", "", account, fields{
			"roleRef":  fields{"apiGroup": accessRBAC, "kind": "ClusterRole", "name": account},
			"subjects": []fields{{"kind": "ServiceAccount", "name": account, "namespace": ns}},
		}),
	}
}

func accessResources(c instance.Config) []kubernetes.Object {
	type fields = kubernetes.Fields
	const apps = coreapi.DefaultWorkloads
	const name = AccessController
	local := append(discoveryRules(),
		fields{"apiGroups": []string{"helm.toolkit.fluxcd.io"}, "resources": []string{"helmreleases"}, "verbs": []string{"list"}},
		fields{"apiGroups": []string{accessRBAC}, "resources": []string{"roles"}, "verbs": []string{"list", "create", "update", "delete", "bind", "escalate"}},
		fields{"apiGroups": []string{accessRBAC}, "resources": []string{"rolebindings"}, "verbs": []string{"list", "create", "delete"}},
	)
	objects := append(WorkloadRoles(), delegatedPolicies(c.Cluster.Trust.SystemUID)...)
	objects = append(objects,
		kubernetes.Resource("v1", "ServiceAccount", coreapi.OperatorNamespace, name, fields{"automountServiceAccountToken": true}),
		kubernetes.Resource(accessAPI, "Role", apps, name, fields{"rules": local}),
		controllerBinding(apps, name, name),
		kubernetes.Resource(accessAPI, "Role", coreapi.DefaultSync, name, fields{"rules": []fields{
			{"apiGroups": []string{"source.toolkit.fluxcd.io"}, "resources": []string{"gitrepositories"}, "resourceNames": []string{Binding}, "verbs": []string{"get"}},
			{"apiGroups": []string{"kustomize.toolkit.fluxcd.io"}, "resources": []string{"kustomizations"}, "resourceNames": []string{Binding, ExtensionBinding}, "verbs": []string{"get"}},
		}}),
		controllerBinding(coreapi.DefaultSync, name, name),
	)
	objects = append(objects, clusterGrant(coreapi.OperatorNamespace, name,
		fields{"apiGroups": []string{"apiextensions.k8s.io"}, "resources": []string{"customresourcedefinitions"}, "verbs": []string{"get"}},
		fields{"apiGroups": []string{""}, "resources": []string{"namespaces"}, "verbs": []string{"get", "list", "create"}},
		fields{"apiGroups": []string{""}, "resources": []string{"serviceaccounts"}, "verbs": []string{"get", "create", "delete"}},
		fields{"apiGroups": []string{accessRBAC}, "resources": []string{"rolebindings"}, "verbs": []string{"create"}},
		fields{"apiGroups": []string{accessRBAC}, "resources": []string{"rolebindings"}, "resourceNames": []string{coreapi.ApplicationInstaller}, "verbs": []string{"get", "delete"}},
		fields{"apiGroups": []string{accessRBAC}, "resources": []string{"clusterroles"}, "resourceNames": []string{SharedInstaller, IsolatedInstaller}, "verbs": []string{"bind"}},
	)...)
	for _, rule := range accessPolicies {
		expr := fmt.Sprintf(`variables.target.metadata.labels['chomage.dev/owner'] == 'access' &&
  variables.target.metadata.labels['chomage.dev/instance'] == '%s' &&
  (!has(variables.target.metadata.ownerReferences) || size(variables.target.metadata.ownerReferences) == 0) &&
  (!has(variables.target.metadata.finalizers) || size(variables.target.metadata.finalizers) == 0) &&
  (request.operation != 'UPDATE' || oldObject.metadata.labels == object.metadata.labels) && (`, c.Cluster.Trust.SystemUID) + rule.expression + ")"
		pair := policy(name+"-"+rule.resource, coreapi.OperatorNamespace, name, rule.group, rule.resource, rule.scope, rule.operations, expr)
		if rule.resource == "roles" {
			useRegistryApprovals(pair)
		}
		objects = append(objects, pair...)
	}
	return append(objects, definitionResources(c)...)
}

// Bind only fixed installer roles in reserved namespaces. The two dynamic
// grants live in chomage-apps and can contain only exact external resources.
var publisherRoleGroups = `(!r.apiGroups[0].matches(` + externalGroupPattern + `) ||
   (` + delegatedGroup("r.apiGroups[0]") + ` &&
    (request.operation=='DELETE' ||
     ('group.'+r.apiGroups[0] in params.data &&
      (variables.target.metadata.name=='` + ExtensionReconciler + `' ||
       variables.target.metadata.labels['chomage.dev/api-publisher']==params.data['group.'+r.apiGroups[0]]))))) &&
  `

const providerBindingName = `variables.target.metadata.name=='chomage-api-'+variables.target.metadata.labels['chomage.dev/application']`
const readName = `variables.target.metadata.name=='` + ReadPrefix + `'+variables.target.metadata.labels['chomage.dev/application'] &&
 variables.target.metadata.labels['chomage.dev/runtime-grant']=='true'`
const runtimeBindingName = "(" + providerBindingName + " || (" + readName + "))"
const readIndex = `params.data[variables.target.metadata.labels['chomage.dev/registry']+'.reads']`
const readRole = `
 request.namespace=='chomage-apps' && ` + readName + ` &&
 (request.operation=='DELETE' || (size(variables.target.rules)>0 &&
 variables.target.rules.all(r,
  size(r.apiGroups)==1 && r.apiGroups[0].matches('^[a-z0-9.-]+$') &&
  (!has(r.nonResourceURLs) || size(r.nonResourceURLs)==0) &&
  size(r.resources)>0 && size(r.verbs)>0 &&
  r.resources.all(res, res.matches('^[a-z0-9-]+$') &&
   r.verbs.all(v, v in ['get','list','watch'] &&
    (` + readIndex + `.contains('|'+r.apiGroups[0]+'/'+res+'/'+v+'/|') ||
     (has(r.resourceNames) && size(r.resourceNames)>0 &&
      r.resourceNames.all(n, n.matches('^[a-z0-9.-]+$') &&
       ` + readIndex + `.contains('|'+r.apiGroups[0]+'/'+res+'/'+v+'/'+n+'|'))))))))) ||`

var accessPolicies = []struct {
	group, resource, scope string
	operations             []string
	expression             string
}{
	{"", "namespaces", "Cluster", []string{"CREATE"}, `
 variables.target.metadata.name.matches('^chomage-(work|app)-[a-z][a-z0-9-]{0,47}$') &&
 variables.target.metadata.labels['pod-security.kubernetes.io/enforce']=='restricted' &&
 variables.target.metadata.labels['pod-security.kubernetes.io/audit']=='restricted'`},
	{"", "serviceaccounts", "Namespaced", []string{"CREATE", "DELETE"}, `
 variables.target.automountServiceAccountToken == false &&
 ((request.namespace == 'chomage-apps' && variables.target.metadata.name.matches('^chomage-(work|app)-[a-z][a-z0-9-]{0,47}$')) ||
  (request.namespace.matches('^chomage-app-[a-z][a-z0-9-]{0,47}$') &&
   variables.target.metadata.name == 'chomage-app-'+variables.target.metadata.labels['chomage.dev/application-uid']))`},
	{accessRBAC, "rolebindings", "Namespaced", []string{"CREATE", "DELETE"}, `
 size(variables.target.subjects)==1 && variables.target.subjects[0].kind=='ServiceAccount' &&
 variables.target.roleRef.apiGroup=='rbac.authorization.k8s.io' &&
 ((variables.target.metadata.name=='chomage-release' && variables.target.roleRef.kind=='ClusterRole' &&
   variables.target.subjects[0].namespace=='chomage-apps' && variables.target.subjects[0].name==request.namespace &&
   ((request.namespace.matches('^chomage-app-[a-z][a-z0-9-]{0,47}$') && variables.target.roleRef.name=='` + IsolatedInstaller + `') ||
    (request.namespace.matches('^chomage-work-[a-z][a-z0-9-]{0,47}$') && variables.target.roleRef.name=='` + SharedInstaller + `'))) ||
  (request.namespace=='chomage-apps' && variables.target.roleRef.kind=='Role' &&
   variables.target.roleRef.name==variables.target.metadata.name &&
   ((variables.target.metadata.name=='` + ExtensionReconciler + `' && variables.target.subjects[0].namespace=='chomage-sync' &&
     variables.target.subjects[0].name=='` + ExtensionReconciler + `') ||
    (` + runtimeBindingName + ` &&
     variables.target.subjects[0].namespace=='chomage-app-'+variables.target.metadata.labels['chomage.dev/application'] &&
     variables.target.subjects[0].name=='chomage-app-'+variables.target.metadata.labels['chomage.dev/application-uid']))))`},
	{accessRBAC, "roles", "Namespaced", []string{"CREATE", "UPDATE", "DELETE"}, readRole + `
 request.namespace=='chomage-apps' && size(variables.target.rules)>0 &&
 variables.target.rules.all(r,
  size(r.apiGroups)==1 && r.apiGroups[0].matches('^[a-z0-9-]+([.][a-z0-9-]+)+$') &&
  ` + publisherRoleGroups + `size(r.resources)==1 &&
  (!has(r.nonResourceURLs) || size(r.nonResourceURLs)==0) &&
  (variables.target.metadata.name=='` + ExtensionReconciler + `'
   ? r.resources[0].matches('^[a-z][a-z0-9-]*$') && r.verbs==['get','list','watch','create','patch','update','delete']
   : variables.target.metadata.name=='chomage-api-'+variables.target.metadata.labels['chomage.dev/application'] &&
    ((r.resources[0].matches('^[a-z][a-z0-9-]*$') && r.verbs==['get','list','watch']) ||
     (r.resources[0].matches('^[a-z][a-z0-9-]*/status$') && r.verbs==['get','patch','update']))))`},
}

func policy(name, ns, sa, group, resource, scope string, operations []string, expr string) []kubernetes.Object {
	type fields = kubernetes.Fields
	const admission = "admissionregistration.k8s.io/v1"
	return []kubernetes.Object{
		kubernetes.Resource(admission, "ValidatingAdmissionPolicy", "", name, fields{"spec": fields{
			"failurePolicy": "Fail",
			"matchConstraints": fields{"matchPolicy": "Equivalent", "objectSelector": fields{}, "namespaceSelector": fields{},
				"resourceRules": []fields{{"apiGroups": []string{group}, "apiVersions": []string{"v1"}, "resources": []string{resource}, "operations": operations, "scope": scope}}},
			"matchConditions": []fields{{"name": "principal", "expression": "request.userInfo.username == 'system:serviceaccount:" + ns + ":" + sa + "'"}},
			"variables":       []fields{{"name": "target", "expression": "request.operation == 'DELETE' ? oldObject : object"}},
			"validations":     []fields{{"expression": expr, "reason": "Forbidden", "message": "Resource outside the delegated scope for " + sa}},
		}}),
		kubernetes.Resource(admission, "ValidatingAdmissionPolicyBinding", "", name, fields{"spec": fields{
			"policyName": name, "validationActions": []string{"Deny"},
		}}),
	}
}
