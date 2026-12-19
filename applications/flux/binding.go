// Package flux provides the initial Git trust binding for Flux.
package flux

import (
	"encoding/base64"
	"encoding/json"
	"slices"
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

func PullSecret(namespace string, auth []byte) kubernetes.Object {
	return kubernetes.Resource("v1", "Secret", namespace, RegistrySecret, kubernetes.Fields{
		"type": "kubernetes.io/dockerconfigjson",
		"data": kubernetes.Fields{".dockerconfigjson": base64.StdEncoding.EncodeToString(auth)},
	})
}

// BindingResources contains platform objects only. Never serialize the returned
// Secret to Git, a file, an apply annotation or a diagnostic.
func BindingResources(c intent.Config, identity, knownHosts []byte) []kubernetes.Object {
	if c.GitOps == nil {
		return nil
	}
	g := c.GitOps
	syncNS, apps := g.SyncNamespace, g.WorkloadNamespace
	namespace := func(n string) kubernetes.Object {
		ns := kubernetes.Resource("v1", "Namespace", "", n, nil)
		ns.Metadata.Labels = map[string]string{"pod-security.kubernetes.io/enforce": "restricted", "pod-security.kubernetes.io/audit": "restricted"}
		return ns
	}
	verbs := []string{"get", "list", "watch", "create", "patch", "update", "delete"}
	const rbac = "rbac.authorization.k8s.io"
	var resources []string
	var crds []kubernetes.Object
	for _, definition := range definitions() {
		crds = append(crds, definition.crd())
		if definition.kind != "Application" {
			resources = append(resources, definition.plural())
		}
	}
	rules := []kubernetes.Fields{{"apiGroups": []string{"chomage.dev"}, "resources": resources, "verbs": verbs}}
	if c.Charts != "" {
		rules = append(rules, kubernetes.Fields{"apiGroups": []string{"chomage.dev"}, "resources": []string{"applications"}, "verbs": verbs})
	}
	objects := []kubernetes.Object{
		namespace(syncNS), namespace(apps),
		kubernetes.Resource("v1", "ServiceAccount", syncNS, Reconciler, kubernetes.Fields{"automountServiceAccountToken": false}),
		kubernetes.Resource(rbac+"/v1", "Role", apps, Reconciler, kubernetes.Fields{
			"rules": rules,
		}),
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
	}
	objects = append(objects, crds...)
	if c.Charts != "" {
		objects = append(objects, charts(apps, c.Charts, verbs, c.PullRegistry().Credential != "")...)
		if c.OperatorImageRef() != "" {
			objects = slices.Insert(objects, 2, namespace(intent.OperatorNamespace))
			objects = append(objects, operatorResources(c, verbs)...)
			objects = append(objects, selfUpdateResources(c.Cluster.Operator.SelfUpdate)...)
		}
	}
	// Delivery activates this binding after the APIs and accounts exist, before the operator rollout.
	objects = append(objects, kubernetes.Resource(kustomizev1.GroupVersion.String(), "Kustomization", syncNS, Binding, kubernetes.Fields{
		"spec": fluxSpec(kustomizev1.KustomizationSpec{
			Interval: metav1.Duration{Duration: time.Minute}, Timeout: &metav1.Duration{Duration: 2 * time.Minute}, Path: "./", Prune: true, DeletionPolicy: "Orphan",
			ServiceAccountName: Reconciler, TargetNamespace: apps, SourceRef: kustomizev1.CrossNamespaceSourceReference{Kind: "GitRepository", Name: Binding},
		}),
	}))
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
