// Package flux provides the initial Git trust binding for Flux.
package flux

import (
	"encoding/base64"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const (
	Binding       = "chomage"
	Reconciler    = "chomage-reconcile"
	KeySecret     = "chomage-git"
	OwnerLabel    = "chomage.dev/owner"
	InstanceLabel = "chomage.dev/instance"
	Owner         = "bootstrap"
)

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
	rules := []kubernetes.Fields{{"apiGroups": []string{""}, "resources": []string{"configmaps"}, "verbs": verbs}}
	if c.Charts != "" {
		rules = append(rules, kubernetes.Fields{"apiGroups": []string{"helm.toolkit.fluxcd.io"}, "resources": []string{"helmreleases"}, "verbs": verbs})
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
		kubernetes.Resource("source.toolkit.fluxcd.io/v1", "GitRepository", syncNS, Binding, kubernetes.Fields{
			"spec": kubernetes.Fields{"url": g.Repository, "ignore": ignore, "interval": "1m0s", "ref": kubernetes.Fields{"branch": g.Branch}, "secretRef": kubernetes.Fields{"name": KeySecret}},
		}),
		kubernetes.Resource("kustomize.toolkit.fluxcd.io/v1", "Kustomization", syncNS, Binding, kubernetes.Fields{
			"spec": kubernetes.Fields{
				"interval": "1m0s", "timeout": "2m0s", "path": "./", "patches": Translation(), "prune": true, "deletionPolicy": "Orphan",
				"serviceAccountName": Reconciler, "targetNamespace": apps,
				"sourceRef": kubernetes.Fields{"kind": "GitRepository", "name": Binding},
			},
		}),
	}
	if c.Charts != "" {
		last := objects[len(objects)-1]
		objects = append(objects[:len(objects)-1], charts(apps, c.Charts, verbs)...)
		objects = append(objects, last)
	}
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
