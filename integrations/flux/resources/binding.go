// Package resources defines the bootstrap-owned Kubernetes objects for Flux.
package resources

import (
	"encoding/base64"
	"encoding/json"
	"time"

	kustomizev1 "github.com/fluxcd/kustomize-controller/api/v1"
	"github.com/fluxcd/pkg/apis/meta"
	sourcev1 "github.com/fluxcd/source-controller/api/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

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

// Keep the approved Key reference with both sides of the binding. A Git
// edit to a Registry must never silently select an old login.
func ChartSource(namespace, name string, registry intent.Registry) kubernetes.Object {
	var secret string
	if registry.Credential != "" {
		secret = intent.ChartSecret(name)
	}
	o := chartRepository(namespace, name, "oci://"+registry.Repository, secret)
	o.Metadata.Labels = map[string]string{intent.RegistryCredentialLabel: registry.Credential}
	return o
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

func instanceRole(c intent.Config, resources []string) kubernetes.Object {
	verbs := resourceVerbs()
	rules := []kubernetes.Fields{{"apiGroups": []string{"chomage.dev"}, "resources": resources, "verbs": verbs}}
	if c.Charts != "" {
		rules = append(rules, kubernetes.Fields{"apiGroups": []string{"chomage.dev"}, "resources": []string{"applications"}, "verbs": verbs})
	}
	return kubernetes.Resource("rbac.authorization.k8s.io/v1", "Role", intent.DefaultWorkloads, Reconciler, kubernetes.Fields{"rules": rules})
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
	var dependencies []kustomizev1.DependencyReference
	if c.PlatformRef() != "" {
		for _, ns := range PlatformNamespaces() {
			objects = append(objects, namespace(ns))
		}
		dependencies = []kustomizev1.DependencyReference{{Name: intent.CRDSource}}
	}
	objects = append(objects,
		kubernetes.Resource("v1", "ServiceAccount", syncNS, Reconciler, kubernetes.Fields{"automountServiceAccountToken": false}),
		instanceRole(c, instanceResources()),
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
	if c.Charts != "" {
		names := c.ChartRegistries()
		if c.Registry == "" && c.PlatformRef() == "" && len(names) == 0 {
			objects = append(objects, chartRepository(apps, Binding, c.Charts, ""))
		}
		for _, name := range names {
			objects = append(objects, ChartSource(apps, name, c.Registries[name]))
		}
		if c.PlatformRef() != "" {
			objects = append(objects, crdResources(CRDNames())...)
			objects = append(objects, operatorResources(verbs)...)
			objects = append(objects, provisionerResources(c, verbs)...)
			objects = append(objects, editorResources(syncNS, verbs)...)
			objects = append(objects, platformResources(c)...)
			objects = append(objects, selfUpdateResources(c.Cluster.Operator.SelfUpdate)...)
		}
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
