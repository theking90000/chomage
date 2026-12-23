package resources

import (
	"maps"
	"slices"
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

const PublisherPolicy = "chomage-publisher-definitions"

func delegatedGroup(group string) string {
	return group + `.matches('^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?[.]chomage[.]dev$') &&
 !(` + group + ` in ['networking.chomage.dev','editor.chomage.dev','updater.chomage.dev','git.chomage.dev'])`
}

func useRegistryApprovals(pair []kubernetes.Object) {
	type fields = kubernetes.Fields
	pair[0].Fields["spec"].(fields)["paramKind"] = fields{"apiVersion": "v1", "kind": "ConfigMap"}
	pair[1].Fields["spec"].(fields)["paramRef"] = fields{"name": coreapi.RegistryApprovals, "namespace": coreapi.DefaultWorkloads, "parameterNotFoundAction": "Deny"}
}

// Each approved package has a distinct authenticated writer. The shared
// installer remains unable to write any group under chomage.dev.
func PublisherResources(id string) []kubernetes.Object {
	type fields = kubernetes.Fields
	const ns = coreapi.DefaultWorkloads
	objects := []kubernetes.Object{
		kubernetes.Resource("v1", "ServiceAccount", ns, id, fields{"automountServiceAccountToken": false}),
		kubernetes.Resource(accessAPI, "ClusterRoleBinding", "", id, fields{
			"roleRef":  fields{"apiGroup": accessRBAC, "kind": "ClusterRole", "name": coreapi.DefinitionInstaller},
			"subjects": []fields{{"kind": "ServiceAccount", "namespace": ns, "name": id}},
		}),
	}
	for i := range objects {
		objects[i].Metadata.Labels = map[string]string{coreapi.PublisherLabel: id}
	}
	return objects
}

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
	pair := policy(PublisherPolicy, apps, coreapi.PublisherPrefix, "apiextensions.k8s.io", "customresourcedefinitions", "Cluster", writes, publisherValidation(instance))
	useRegistryApprovals(pair)
	// Match publishers even without labels. A labeled dry run also lets
	// bootstrap prove enforcement without impersonating a publisher.
	pair[0].Fields["spec"].(fields)["matchConditions"] = []fields{{"name": "principal", "expression": `
request.userInfo.username.startsWith('system:serviceaccount:` + apps + ":" + coreapi.PublisherPrefix + `') ||
(request.dryRun == true && has(object.metadata.labels) && '` + coreapi.PublisherLabel + `' in object.metadata.labels)`}}
	objects = append(objects, pair...)
	publishers := map[string]bool{}
	for registry, r := range c.Registries {
		for _, chart := range r.APIGroups {
			publishers[r.Publisher(coreapi.Package{Registry: registry, Name: chart})] = true
		}
	}
	for _, id := range slices.Sorted(maps.Keys(publishers)) {
		objects = append(objects, PublisherResources(id)...)
	}
	for _, rule := range []struct{ group, resource, nameCheck, expr string }{
		{"source.toolkit.fluxcd.io", "ocirepositories", packageSourceNames, packageValidation()},
		{"kustomize.toolkit.fluxcd.io", "kustomizations", definitionName, syncValidation},
	} {
		id := name + "-" + rule.resource
		expr := providerValidation(rule.nameCheck) + " && object.metadata.labels['chomage.dev/instance']==" + strconv.Quote(instance) + " && (" + rule.expr + ")"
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
		useRegistryApprovals(pair)
		objects = append(objects, pair...)
	}
	return objects
}

const definitionName = "object.metadata.name == 'chomage-def-'+object.metadata.labels['chomage.dev/application']"

func providerValidation(name string) string {
	return `
request.namespace == 'chomage-apps' &&
` + name + ` &&
object.metadata.labels['chomage.dev/application'] != 'chomage' &&
size(object.metadata.ownerReferences)==1 &&
object.metadata.ownerReferences[0].apiVersion == 'chomage.dev/v1' &&
object.metadata.ownerReferences[0].kind == 'Application' &&
object.metadata.ownerReferences[0].controller &&
object.metadata.ownerReferences[0].name == object.metadata.labels['chomage.dev/application'] &&
object.metadata.ownerReferences[0].uid == object.metadata.labels['chomage.dev/application-uid'] &&
(oldObject == null || oldObject.metadata.ownerReferences == object.metadata.ownerReferences)`
}

const publisherSourceName = `(` + definitionName + ` ||
 (object.metadata.name.startsWith('` + coreapi.PublisherPrefix + `') &&
  params.data[object.metadata.name+'.registry'] == variables.registry &&
  params.data[object.metadata.name+'.url'] == object.spec.url))`

const packageName = "object.metadata.name == 'chomage-meta-'+object.metadata.labels['chomage.dev/application']"
const packageSourceNames = "(" + packageName + " || " + publisherSourceName + ")"

func packageValidation() string {
	return packageName + " ? (" + trustedSource + ` && object.spec.provider=='generic' &&
 object.spec.layerSelector.operation=='copy' &&
 object.spec.layerSelector.mediaType=='application/vnd.cncf.helm.chart.content.v1.tar+gzip' &&
 !has(object.spec.ignore)) : (` + sourceValidation() + ")"
}

func sourceValidation() string {
	return trustedSource + ` && object.spec.provider == 'generic' && has(object.spec.ref.digest) &&
 object.spec.layerSelector.operation=='extract' &&
 object.spec.layerSelector.mediaType=='application/vnd.cncf.helm.chart.content.v1.tar+gzip' &&
 object.spec.ignore==` + strconv.Quote(definitions.Ignore)
}

const publisherSyncSource = `object.spec.sourceRef.kind=='OCIRepository' &&
(object.spec.serviceAccountName=='` + coreapi.DefinitionInstaller + `'
 ? object.spec.sourceRef.name==object.metadata.name
 : object.spec.serviceAccountName.startsWith('` + coreapi.PublisherPrefix + `') &&
   object.spec.serviceAccountName==object.spec.sourceRef.name &&
   params.data[object.spec.serviceAccountName+'.registry']==object.metadata.labels['chomage.dev/registry'] &&
   object.spec.commonMetadata.labels['chomage.dev/api-publisher']==object.spec.serviceAccountName) &&
`

const syncValidation = `
object.spec.path=='./' && object.spec.wait && !object.spec.prune && !object.spec.force &&
object.spec.deletionPolicy=='Orphan' &&
` + publisherSyncSource + `!has(object.spec.sourceRef.namespace) && !has(object.spec.kubeConfig) &&
!has(object.spec.patches) && !has(object.spec.components) && !has(object.spec.postBuild) &&
!has(object.spec.decryption) && !has(object.spec.targetNamespace) &&
object.spec.commonMetadata.labels['chomage.dev/owner']=='extensions' &&
object.spec.commonMetadata.labels['chomage.dev/instance']==object.metadata.labels['chomage.dev/instance'] &&
object.spec.commonMetadata.labels['chomage.dev/application']==object.metadata.labels['chomage.dev/application'] &&
object.spec.commonMetadata.labels['chomage.dev/application-uid']==object.metadata.labels['chomage.dev/application-uid']`

func definitionValidation(instance string) string {
	return `
object.spec.group.contains('.') && !object.spec.group.matches(` + externalGroupPattern + `) &&` + ownedDefinition(instance)
}

func publisherValidation(instance string) string {
	return delegatedGroup("object.spec.group") + ` &&
 request.userInfo.username == 'system:serviceaccount:chomage-apps:' + params.data['group.'+object.spec.group] &&
 object.metadata.labels['chomage.dev/api-publisher'] == params.data['group.'+object.spec.group] &&
 (oldObject == null || oldObject.metadata.labels['chomage.dev/api-publisher'] == object.metadata.labels['chomage.dev/api-publisher']) &&` + ownedDefinition(instance)
}

func ownedDefinition(instance string) string {
	return `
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
