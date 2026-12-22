// Package resources defines the bootstrap-owned Kubernetes objects for Flux.
package resources

import (
	"encoding/base64"
	"encoding/json"
	"maps"
	"slices"
	"time"

	kustomizev1 "github.com/fluxcd/kustomize-controller/api/v1"
	"github.com/fluxcd/pkg/apis/meta"
	sourcev1 "github.com/fluxcd/source-controller/api/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Flux visits files even when their parent directory is filtered. Its
// matcher checks every path component, so explicitly allowing directories
// would also include the non-YAML files inside them.
const ignore = "*\n!*.yaml\n*.yaml/\n.*\n[Kk]ustomization.yaml\n"

const (
	Binding        = "chomage"
	Reconciler     = "chomage-reconcile"
	KeySecret      = "git-reader"
	WriterSecret   = "git-writer"
	RegistrySecret = "chomage-registry"
	OwnerLabel     = "chomage.dev/owner"
	InstanceLabel  = "chomage.dev/instance"
	Owner          = "bootstrap"
)

// Preserve the SDK's JSON field names and duration encoding in YAML exports too.
func fluxSpec(spec any) kubernetes.Fields {
	raw, err := json.Marshal(spec)
	if err != nil {
		panic(err)
	}
	var result kubernetes.Fields
	if err = json.Unmarshal(raw, &result); err != nil {
		panic(err)
	}
	return result
}

// Kubernetes admission and registry clients consume the same bootstrap
// decision. Never copy a credential or its contents into the approval map.
func registryApprovals(c intent.Config) kubernetes.Object {
	data := kubernetes.Fields{}
	for name, r := range c.Registries {
		data[name] = r.Repository
		data[name+".credential"] = r.Credential
	}
	return kubernetes.Resource("v1", "ConfigMap", intent.DefaultWorkloads, intent.RegistryApprovals, kubernetes.Fields{"data": data})
}

func ChartCredential(namespace, name, ref string, auth []byte) kubernetes.Object {
	o := PullSecret(namespace, auth)
	o.Metadata.Name = intent.ChartSecret(name)
	o.Metadata.Labels = map[string]string{intent.RegistryCredentialLabel: ref}
	return o
}

func PullSecret(namespace string, auth []byte) kubernetes.Object {
	return kubernetes.Resource("v1", "Secret", namespace, RegistrySecret, kubernetes.Fields{
		"type": "kubernetes.io/dockerconfigjson",
		"data": kubernetes.Fields{".dockerconfigjson": base64.StdEncoding.EncodeToString(auth)},
	})
}

// Keep each group's resources in its own rule. Combining the groups and
// resources would authorize every pairing, including unrelated future APIs.
func instanceRole(c intent.Config, external map[string][]string) kubernetes.Object {
	verbs := resourceVerbs()
	var rules []kubernetes.Fields
	var applications string
	byGroup := map[string][]string{}
	for _, d := range intent.ResourceKinds() {
		if d.Group == intent.CoreGroup && d.Kind == "Application" {
			applications = d.Resource
			continue
		}
		byGroup[d.Group] = append(byGroup[d.Group], d.Resource)
	}
	for _, group := range slices.Sorted(maps.Keys(byGroup)) {
		rules = append(rules, kubernetes.Fields{"apiGroups": []string{group}, "resources": byGroup[group], "verbs": verbs})
	}
	// Application writes can delegate workload creation. Grant them separately.
	if len(c.Applications) != 0 && applications != "" {
		rules = append(rules, kubernetes.Fields{"apiGroups": []string{intent.CoreGroup}, "resources": []string{applications}, "verbs": verbs})
	}
	for _, group := range slices.Sorted(maps.Keys(external)) {
		rules = append(rules, kubernetes.Fields{"apiGroups": []string{group}, "resources": external[group], "verbs": verbs})
	}
	return approval(kubernetes.Resource("rbac.authorization.k8s.io/v1", "Role", intent.DefaultWorkloads, Reconciler, kubernetes.Fields{"rules": rules}), external)
}

// BindingResources contains platform objects only. Never serialize the returned
// Secret to Git, a file, an apply annotation or a diagnostic.
func BindingResources(c intent.Config, identity, knownHosts []byte) []kubernetes.Object {
	if c.GitOps == nil {
		return nil
	}
	g := c.GitOps
	const syncNS, apps = intent.DefaultSync, intent.DefaultWorkloads
	verbs := resourceVerbs()
	const rbac = "rbac.authorization.k8s.io"
	objects := []kubernetes.Object{namespace(syncNS), namespace(apps)}
	definitions, external := applicationDefinitions(c)
	objects = append(objects, definitions...)
	var dependencies []kustomizev1.DependencyReference
	if c.PlatformRef() != "" {
		for _, ns := range PlatformNamespaces() {
			objects = append(objects, namespace(ns))
		}
		dependencies = []kustomizev1.DependencyReference{{Name: intent.CRDSource}}
	}
	objects = append(objects,
		kubernetes.Resource("v1", "ServiceAccount", syncNS, Reconciler, kubernetes.Fields{"automountServiceAccountToken": false}),
		instanceRole(c, external),
		kubernetes.Resource(rbac+"/v1", "RoleBinding", apps, Reconciler, kubernetes.Fields{
			"roleRef":  kubernetes.Fields{"apiGroup": rbac, "kind": "Role", "name": Reconciler},
			"subjects": []kubernetes.Fields{{"kind": "ServiceAccount", "name": Reconciler, "namespace": syncNS}},
		}),
		kubernetes.Resource("v1", "Secret", syncNS, KeySecret, kubernetes.Fields{
			"type": "Opaque", "immutable": true,
			"data": kubernetes.Fields{"identity": base64.StdEncoding.EncodeToString(identity), "known_hosts": base64.StdEncoding.EncodeToString(knownHosts)},
		}),
		kubernetes.Resource(sourcev1.GroupVersion.String(), "GitRepository", syncNS, Binding, kubernetes.Fields{
			"spec": fluxSpec(sourcev1.GitRepositorySpec{URL: g.Repository, Ignore: new(ignore), Interval: metav1.Duration{Duration: time.Minute}, Reference: &sourcev1.GitRepositoryRef{Branch: g.Branch}, SecretRef: &meta.LocalObjectReference{Name: KeySecret}}),
		}),
	)
	if len(c.Registries) != 0 {
		objects = append(objects, registryApprovals(c))
	}
	if c.PlatformRef() != "" {
		objects = append(objects, crdResources()...)
		objects = append(objects, permissionAdmission(external)...)
		objects = append(objects, operatorResources(verbs)...)
		objects = append(objects, statusControllers()...)
		objects = append(objects, editorResources(syncNS, verbs)...)
		objects = append(objects, updaterResources(c, verbs)...)
		objects = append(objects, platformResources(c)...)
		objects = append(objects, selfUpdateResources(c.Cluster.Operator.SelfUpdate)...)
	}
	objects = append(objects, kubernetes.Resource(kustomizev1.GroupVersion.String(), "Kustomization", syncNS, Binding, kubernetes.Fields{
		"spec": fluxSpec(kustomizev1.KustomizationSpec{
			Interval: metav1.Duration{Duration: time.Minute}, Timeout: &metav1.Duration{Duration: 2 * time.Minute}, Path: "./", Prune: true, DeletionPolicy: "Orphan",
			ServiceAccountName: Reconciler, TargetNamespace: apps, DependsOn: dependencies,
			SourceRef: kustomizev1.CrossNamespaceSourceReference{Kind: "GitRepository", Name: Binding},
		}),
	}))
	return Owned(c, objects)
}

func namespace(name string) kubernetes.Object {
	ns := kubernetes.Resource("v1", "Namespace", "", name, nil)
	ns.Metadata.Labels = map[string]string{"pod-security.kubernetes.io/enforce": "restricted", "pod-security.kubernetes.io/audit": "restricted"}
	return ns
}

func resourceVerbs() []string {
	return []string{"get", "list", "watch", "create", "patch", "update", "delete"}
}

// Owned labels the complete set of objects managed by bootstrap for this instance.
func Owned(c intent.Config, objects []kubernetes.Object) []kubernetes.Object {
	for i := range objects {
		labels := objects[i].Metadata.Labels
		if labels == nil {
			labels = map[string]string{}
			objects[i].Metadata.Labels = labels
		}
		labels[OwnerLabel] = Owner
		labels[InstanceLabel] = c.Cluster.Trust.SystemUID
	}
	return objects
}
