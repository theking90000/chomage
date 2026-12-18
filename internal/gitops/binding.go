package gitops

import (
	"encoding/base64"

	"github.com/theking90000/chomage/internal/intent"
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
func BindingResources(c intent.Config, identity, knownHosts []byte) []Object {
	if c.GitOps == nil {
		return nil
	}
	g := c.GitOps
	syncNS, apps := g.SyncNamespace, g.WorkloadNamespace
	namespace := func(n string) Object {
		ns := Resource("v1", "Namespace", "", n, nil)
		ns.Metadata.Labels = map[string]string{"pod-security.kubernetes.io/enforce": "restricted", "pod-security.kubernetes.io/audit": "restricted"}
		return ns
	}
	verbs := []string{"get", "list", "watch", "create", "patch", "update", "delete"}
	const rbac = "rbac.authorization.k8s.io"
	objects := []Object{
		namespace(syncNS), namespace(apps),
		Resource("v1", "ServiceAccount", syncNS, Reconciler, Fields{"automountServiceAccountToken": false}),
		Resource(rbac+"/v1", "Role", apps, Reconciler, Fields{
			"rules": []Fields{
				{"apiGroups": []string{""}, "resources": []string{"configmaps", "services"}, "verbs": verbs},
				{"apiGroups": []string{"apps"}, "resources": []string{"deployments"}, "verbs": verbs},
			},
		}),
		Resource(rbac+"/v1", "RoleBinding", apps, Reconciler, Fields{
			"roleRef":  Fields{"apiGroup": rbac, "kind": "Role", "name": Reconciler},
			"subjects": []Fields{{"kind": "ServiceAccount", "name": Reconciler, "namespace": syncNS}},
		}),
		Resource("v1", "Secret", syncNS, KeySecret, Fields{
			"type": "Opaque", "immutable": true,
			"data": Fields{"identity": base64.StdEncoding.EncodeToString(identity), "known_hosts": base64.StdEncoding.EncodeToString(knownHosts)},
		}),
		Resource("source.toolkit.fluxcd.io/v1", "GitRepository", syncNS, Binding, Fields{
			"spec": Fields{"url": g.Repository, "interval": "1m0s", "ref": Fields{"branch": g.Branch}, "secretRef": Fields{"name": KeySecret}},
		}),
		Resource("kustomize.toolkit.fluxcd.io/v1", "Kustomization", syncNS, Binding, Fields{
			"spec": Fields{
				"interval": "1m0s", "timeout": "2m0s", "path": "./", "prune": true, "deletionPolicy": "Orphan",
				"serviceAccountName": Reconciler, "targetNamespace": apps,
				"sourceRef": Fields{"kind": "GitRepository", "name": Binding},
			},
		}),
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
