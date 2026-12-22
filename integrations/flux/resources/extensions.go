package resources

import (
	"strconv"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/core/definitions"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const DefinitionSourcePolicy = coreapi.DefinitionInstaller + "-ocirepositories"

// The same operator manages definition sources and, when delegated, the
// platform digest. Only that one UPDATE belongs to the self-update policy.
const DefinitionSourceMatch = "request.operation != 'UPDATE' || request.namespace != '" + coreapi.PlatformNamespace + "' || request.name != '" + coreapi.PlatformSource + "'"

const externalGroupPattern = `'^(.*[.])?(chomage[.]dev|k8s[.]io|kubernetes[.]io|fluxcd[.]io|x-k8s[.]io)$'`

// The definition installer is impersonated by Flux. Workloads and their
// Helm installers have no access to cluster-wide definitions.
func definitionResources(c instance.Config) []kubernetes.Object {
	type fields = kubernetes.Fields
	const apps = coreapi.DefaultWorkloads
	const name = coreapi.DefinitionInstaller
	instance := c.Cluster.Trust.SystemUID
	objects := clusterGrant(apps, name, fields{"apiGroups": []string{"apiextensions.k8s.io"}, "resources": []string{"customresourcedefinitions"}, "verbs": []string{"get", "list", "watch", "create", "patch", "update"}})
	objects = append(objects, kubernetes.Resource("v1", "ServiceAccount", apps, name, fields{"automountServiceAccountToken": false}))
	writes := []string{"CREATE", "UPDATE"}
	objects = append(objects, policy(name, apps, name, "apiextensions.k8s.io", "customresourcedefinitions", "Cluster", writes, definitionValidation(instance))...)
	for _, rule := range []struct{ group, resource, expr string }{
		{"source.toolkit.fluxcd.io", "ocirepositories", sourceValidation()},
		{"kustomize.toolkit.fluxcd.io", "kustomizations", syncValidation},
	} {
		id := name + "-" + rule.resource
		expr := providerValidation + " && object.metadata.labels['chomage.dev/instance']==" + strconv.Quote(instance) + " && (" + rule.expr + ")"
		pair := policy(id, coreapi.OperatorNamespace, Operator, rule.group, rule.resource, "Namespaced", writes, expr)
		spec := pair[0].Fields["spec"].(fields)
		if id == DefinitionSourcePolicy {
			spec["matchConditions"] = append(spec["matchConditions"].([]fields), fields{
				"name": "definition-source", "expression": DefinitionSourceMatch,
			})
			spec["variables"] = []fields{
				{"name": "registry", "expression": "object.metadata.labels['" + coreapi.RegistryLabel + "']"},
				{"name": "source", "expression": "object.spec"},
			}
		}
		spec["paramKind"] = fields{"apiVersion": "v1", "kind": "ConfigMap"}
		pair[1].Fields["spec"].(fields)["paramRef"] = fields{"name": coreapi.RegistryApprovals, "namespace": apps, "parameterNotFoundAction": "Deny"}
		objects = append(objects, pair...)
	}
	return objects
}

const providerValidation = `
request.namespace == 'chomage-apps' &&
object.metadata.name == 'chomage-def-'+object.metadata.labels['chomage.dev/application'] &&
object.metadata.labels['chomage.dev/application'] != 'chomage' &&
size(object.metadata.ownerReferences)==1 &&
object.metadata.ownerReferences[0].apiVersion == 'chomage.dev/v1' &&
object.metadata.ownerReferences[0].kind == 'Application' &&
object.metadata.ownerReferences[0].controller &&
object.metadata.ownerReferences[0].name == object.metadata.labels['chomage.dev/application'] &&
object.metadata.ownerReferences[0].uid == object.metadata.labels['chomage.dev/application-uid'] &&
(oldObject == null || oldObject.metadata.ownerReferences == object.metadata.ownerReferences)`

func sourceValidation() string {
	return trustedSource + ` && object.spec.provider == 'generic' && has(object.spec.ref.digest) &&
 object.spec.layerSelector.operation=='extract' &&
 object.spec.layerSelector.mediaType=='application/vnd.cncf.helm.chart.content.v1.tar+gzip' &&
 object.spec.ignore==` + strconv.Quote(definitions.Ignore)
}

const syncValidation = `
object.spec.path=='./' && object.spec.wait && !object.spec.prune && !object.spec.force &&
object.spec.deletionPolicy=='Orphan' &&
object.spec.serviceAccountName=='` + coreapi.DefinitionInstaller + `' &&
object.spec.sourceRef.kind=='OCIRepository' && object.spec.sourceRef.name==object.metadata.name &&
!has(object.spec.sourceRef.namespace) && !has(object.spec.kubeConfig) &&
!has(object.spec.patches) && !has(object.spec.components) && !has(object.spec.postBuild) &&
!has(object.spec.decryption) && !has(object.spec.targetNamespace) &&
object.spec.commonMetadata.labels['chomage.dev/owner']=='extensions' &&
object.spec.commonMetadata.labels['chomage.dev/instance']==object.metadata.labels['chomage.dev/instance'] &&
object.spec.commonMetadata.labels['chomage.dev/application']==object.metadata.labels['chomage.dev/application'] &&
object.spec.commonMetadata.labels['chomage.dev/application-uid']==object.metadata.labels['chomage.dev/application-uid']`

func definitionValidation(instance string) string {
	return `
object.spec.group.contains('.') && !object.spec.group.matches(` + externalGroupPattern + `) &&
object.spec.scope == 'Namespaced' && size(object.spec.versions) == 1 &&
object.spec.versions[0].served && object.spec.versions[0].storage &&
(!has(object.spec.conversion) || object.spec.conversion.strategy == 'None') &&
object.metadata.labels['chomage.dev/owner'] == 'extensions' &&
object.metadata.labels['chomage.dev/instance'] == ` + strconv.Quote(instance) + ` &&
object.metadata.labels['chomage.dev/application-uid'] != '' &&
object.metadata.labels['kustomize.toolkit.fluxcd.io/namespace'] == 'chomage-apps' &&
object.metadata.labels['kustomize.toolkit.fluxcd.io/name'] == 'chomage-def-'+object.metadata.labels['chomage.dev/application'] &&
(!has(object.metadata.ownerReferences) || size(object.metadata.ownerReferences)==0) &&
(oldObject == null || (
 oldObject.metadata.labels['kustomize.toolkit.fluxcd.io/namespace'] == 'chomage-apps' &&
 oldObject.metadata.labels['kustomize.toolkit.fluxcd.io/name'] == object.metadata.labels['kustomize.toolkit.fluxcd.io/name'] &&
 oldObject.metadata.labels['chomage.dev/owner'] == 'extensions' &&
 oldObject.metadata.labels['chomage.dev/instance'] == object.metadata.labels['chomage.dev/instance'] &&
 oldObject.metadata.labels['chomage.dev/application'] == object.metadata.labels['chomage.dev/application'] &&
 oldObject.metadata.labels['chomage.dev/application-uid'] == object.metadata.labels['chomage.dev/application-uid'] &&
 oldObject.spec.names == object.spec.names &&
 oldObject.spec.group == object.spec.group &&
 oldObject.spec.versions[0].name == object.spec.versions[0].name))`
}
