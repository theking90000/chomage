package delivery

import (
	"context"
	"errors"
	"maps"
	"strings"

	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Git withdrawal cannot revoke a deploy
// key or authorize deletion of bootstrap-owned objects. Surface that work.
func (k client) checkRetainedAccess(ctx context.Context) error {
	g := k.config.GitOps
	for _, o := range []kubernetes.Object{
		kubernetes.Resource("kustomize.toolkit.fluxcd.io/v1", "Kustomization", g.SyncNamespace, flux.RepositoryBinding, nil),
		kubernetes.Resource("v1", "Namespace", "", flux.RepositoryNamespace, nil),
	} {
		if o.Kind == "Namespace" && (g.SyncNamespace == flux.RepositoryNamespace || g.WorkloadNamespace == flux.RepositoryNamespace) {
			continue
		}
		live, err := k.get(ctx, o)
		if err != nil {
			return err
		}
		if live != nil && field(live, "metadata", "labels", flux.OwnerLabel) == flux.Owner {
			return errors.New("retained repository grant after removal, verify the release has stopped, revoke its writer at the Git host and review the isolated credentials and roles")
		}
	}
	return nil
}

// Refuse unreviewed grants or releases in a dedicated namespace.
func (k client) checkInventory(ctx context.Context, space, api, kind string, approved map[string]string) error {
	items, err := k.list(ctx, api, kind, "/apis/"+api+"/namespaces/"+space+"/"+strings.ToLower(kind)+"s")
	if err != nil {
		return err
	}
	found := map[string]string{}
	for _, item := range items {
		id := field(item, "metadata", "name")
		uid := field(item, "metadata", "uid")
		if id == "" || uid == "" || found[id] != "" || field(item, "metadata", "namespace") != space || child(item, "metadata")["deletionTimestamp"] != nil {
			return errBoundary
		}
		found[id] = uid
	}
	if !maps.Equal(found, approved) {
		return errBoundary
	}
	return nil
}

// The sync and repository namespaces are dedicated to platform use. Check
// every namespaced grant, including an alternate binding to the same Role.
// The caller also checks the actual declarative fields of each object.
func (k client) repositoryBoundary(ctx context.Context, objects []kubernetes.Object, installed int) error {
	const ns = flux.RepositoryNamespace
	syncNS := k.config.GitOps.SyncNamespace
	for _, space := range []string{syncNS, ns} {
		if k.uids["Namespace//"+space] == "" {
			continue
		}
		kinds := []string{"Role", "RoleBinding"}
		if space == syncNS {
			kinds = append(kinds, "Kustomization")
		}
		for _, kind := range kinds {
			api := rbac
			approved := map[string]string{}
			if space == syncNS && kind != "Kustomization" {
				if uid := k.uids[kind+"/"+syncNS+"/"+flux.OperatorSync]; uid != "" {
					approved[flux.OperatorSync] = uid
				}
			}
			if kind == "Kustomization" {
				api = "kustomize.toolkit.fluxcd.io/v1"
				// A waiting reconciler could impersonate the newly authorized account.
				if uid := k.uids["Kustomization/"+syncNS+"/"+flux.Binding]; uid != "" {
					approved[flux.Binding] = uid
				}
			}
			for _, o := range objects[:installed] {
				if o.Kind == kind && o.Metadata.Namespace == space {
					approved[o.Metadata.Name] = k.uids[key(o)]
				}
			}
			if err := k.checkInventory(ctx, space, api, kind, approved); err != nil {
				return err
			}
		}
	}
	if k.uids["Namespace//"+ns] == "" {
		return nil
	}
	if _, app, _ := k.config.RepositoryClient(); app.Repository.Access == "read" {
		writer := kubernetes.Resource("v1", "Secret", ns, flux.RepositoryWriter, nil)
		if live, err := k.get(ctx, writer); err != nil || live != nil {
			return errBoundary
		}
	}
	pods, err := k.list(ctx, "v1", "Pod", "/api/v1/namespaces/"+syncNS+"/pods?fieldSelector=spec.serviceAccountName%3D"+flux.RepositoryBinding+"&limit=1")
	if err != nil || len(pods) != 0 {
		return errBoundary
	}
	if installed == len(objects) {
		return nil
	}
	// Until the HelmRelease is created, no workload may use these credentials.
	// Never give an existing release or a pending controller new authority.
	for _, check := range []struct{ api, kind, resource string }{
		{"v1", "Pod", "pods"},
		{"apps/v1", "Deployment", "deployments"},
		{"apps/v1", "ReplicaSet", "replicasets"},
		{"apps/v1", "StatefulSet", "statefulsets"},
		{"apps/v1", "DaemonSet", "daemonsets"},
		{"batch/v1", "Job", "jobs"},
		{"batch/v1", "CronJob", "cronjobs"},
		{"v1", "ReplicationController", "replicationcontrollers"},
		{"helm.toolkit.fluxcd.io/v2", "HelmRelease", "helmreleases"},
	} {
		prefix := "/apis/" + check.api
		if check.api == "v1" {
			prefix = "/api/v1"
		}
		path := prefix + "/namespaces/" + ns + "/" + check.resource + "?limit=1"
		items, err := k.list(ctx, check.api, check.kind, path)
		if err != nil || len(items) != 0 {
			return errBoundary
		}
	}
	return nil
}
