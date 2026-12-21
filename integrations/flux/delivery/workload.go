package delivery

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func workloadInstaller(name string) bool {
	for _, prefix := range []string{intent.WorkloadPrefix, intent.ApplicationPrefix} {
		if id, ok := strings.CutPrefix(name, prefix); ok {
			return intent.Name(id) && len(id) <= 48
		}
	}
	return false
}

const formerProvisioner = "chomage-provisioner"

// v6 delegated cluster-wide provisioning. Withdraw both grants once the
// old Deployment has gone. Never trust a similarly named foreign binding.
func (k client) retireProvisioner(ctx context.Context, grants map[string]kubernetes.Fields, p *permissionPlan) error {
	var obsolete []action
	for _, ns := range []string{intent.DefaultWorkloads, ""} {
		role := "Role"
		if ns == "" {
			role = "ClusterRole"
		}
		o := kubernetes.Resource(rbac, role+"Binding", ns, formerProvisioner, kubernetes.Fields{
			"roleRef":  kubernetes.Fields{"kind": role, "apiGroup": "rbac.authorization.k8s.io", "name": formerProvisioner},
			"subjects": []kubernetes.Fields{{"kind": "ServiceAccount", "namespace": intent.OperatorNamespace, "name": formerProvisioner}},
		})
		got := grants[key(o)]
		if got == nil {
			continue
		}
		o = flux.Owned(k.config, []kubernetes.Object{o})[0]
		if change, err := inspect(o, got); err != nil || change != nil {
			return errRole
		}
		k.uids[key(o)] = field(got, "metadata", "uid")
		obsolete = append(obsolete, *conditional(o, got))
	}
	if len(obsolete) == 0 {
		return nil
	}
	deployment, err := k.get(ctx, kubernetes.Resource("apps/v1", "Deployment", intent.OperatorNamespace, flux.Operator+"-provision", nil))
	if err != nil {
		return err
	}
	if deployment != nil {
		p.pending = append(p.pending, "Waiting for the v7 bundle to retire the provisioner before replacing its grants")
		return nil
	}
	p.remove = append(p.remove, obsolete...)
	return nil
}

// The default boundary is always available. Named boundaries are derived
// from declarations. Only dedicated clients need a live Application UID.
func (k client) planWorkloads(ctx context.Context, apps map[string]string, p *permissionPlan) error {
	if k.config.PlatformRef() == "" {
		return nil
	}
	targets := map[string]string{intent.WorkloadPrefix + intent.DefaultNamespace: ""}
	for name, a := range k.config.Applications {
		if name == intent.PlatformName {
			continue
		}
		if !intent.ValidNamespace(a.Namespace) || !intent.Name(name) || len(name) > 48 {
			return errRole
		}
		target := a.WorkloadNamespace(name)
		targets[target] = ""
		if a.Namespace == intent.IsolatedNamespace {
			targets[target] = apps[name]
			if apps[name] == "" {
				p.pending = append(p.pending, "Waiting for Flux to apply isolated Application/"+name)
			} else if !intent.UUID(apps[name]) {
				return errRole
			}
		}
	}
	// The installer survives last during removal, so interrupted cleanup
	// remains discoverable even after the last declaration has gone.
	old := map[string]string{}
	used := map[string]bool{}
	if k.uids["Namespace//"+intent.DefaultWorkloads] != "" {
		releases, err := k.list(ctx, "helm.toolkit.fluxcd.io/v2", "HelmRelease", "/apis/helm.toolkit.fluxcd.io/v2/namespaces/"+intent.DefaultWorkloads+"/helmreleases")
		if err != nil {
			return err
		}
		for _, hr := range releases {
			for _, key := range []string{"serviceAccountName", "storageNamespace", "targetNamespace"} {
				used[field(hr, "spec", key)] = true
			}
		}
		accounts, err := k.list(ctx, "v1", "ServiceAccount", "/api/v1/namespaces/"+intent.DefaultWorkloads+"/serviceaccounts")
		if err != nil {
			return err
		}
		for _, sa := range accounts {
			name := field(sa, "metadata", "name")
			if !workloadInstaller(name) || field(sa, "metadata", "labels", flux.OwnerLabel) != flux.Owner {
				continue
			}
			uid := field(sa, "metadata", "labels", intent.ApplicationUIDLabel)
			if field(sa, "metadata", "labels", flux.InstanceLabel) != k.config.Cluster.Trust.SystemUID ||
				strings.HasPrefix(name, intent.ApplicationPrefix) != (uid != "") || uid != "" && !intent.UUID(uid) {
				return errRole
			}
			old[name] = uid
		}
	}
	all := maps.Clone(old)
	maps.Copy(all, targets)
	for _, target := range slices.Sorted(maps.Keys(all)) {
		uid, active := targets[target]
		if active && strings.HasPrefix(target, intent.ApplicationPrefix) && !intent.UUID(uid) {
			continue
		}
		prior, exists := old[target]
		if exists && (!active || prior != uid) {
			// Helm needs the old grant until its finalizer finishes. Never
			// replace the installer under a running or unverified release.
			if used[target] {
				if active {
					// Withhold the replacement client's editor grants too.
					delete(apps, strings.TrimPrefix(target, intent.ApplicationPrefix))
				}
				p.pending = append(p.pending, "Waiting for Helm to finish uninstalling in "+target)
				continue
			}
			if err := k.retireWorkload(ctx, target, prior, active, p); err != nil {
				return err
			}
			if !active {
				continue
			}
			// A replacement may get a fresh runtime after the old grant
			// and installer have been withdrawn. Never carry the UID over.
			for _, o := range flux.WorkloadAccess(k.config, target, uid)[1:] {
				p.apply = append(p.apply, action{object: o, create: true})
			}
			continue
		}
		objects := flux.WorkloadAccess(k.config, target, uid)
		current, err := k.readAll(ctx, objects)
		if err != nil {
			return err
		}
		bound := current[len(objects)-1] != nil
		if !exists {
			if bound {
				return fmt.Errorf("refusing to restore %s under a standing grant", target)
			}
			if used[target] {
				return fmt.Errorf("cannot activate %s under an existing HelmRelease", target)
			}
			if uid != "" && current[0] != nil {
				if err := k.checkWorkloads(ctx, target); err != nil {
					return err
				}
			}
		}
		for i, o := range objects {
			live := current[i]
			k.uids[key(o)] = field(live, "metadata", "uid")
			if live == nil && bound {
				return fmt.Errorf("missing %s under an existing grant", key(o))
			}
			change, err := inspect(o, live)
			if err != nil {
				return fmt.Errorf("inspect %s, %w", key(o), err)
			}
			if change != nil {
				p.apply = append(p.apply, *change)
			}
		}
	}
	return nil
}

// Keep namespace and data. accessChanges reverses withdrawals, so revoke
// the binding first, and remove the discoverable installer last.
func (k client) retireWorkload(ctx context.Context, target, uid string, replacing bool, p *permissionPlan) error {
	objects := flux.WorkloadAccess(k.config, target, uid)
	current, err := k.readAll(ctx, objects)
	if err != nil {
		return err
	}
	if replacing {
		if current[0] == nil {
			return errConcurrent
		}
		if err := k.checkWorkloads(ctx, target); err != nil {
			return err
		}
	}
	var installer *action
	for i, o := range objects {
		live := current[i]
		if live == nil {
			continue
		}
		if change, err := inspect(o, live); err != nil || change != nil {
			return fmt.Errorf("cannot verify obsolete %s", key(o))
		}
		if o.Kind == "Namespace" {
			continue
		}
		k.uids[key(o)] = field(live, "metadata", "uid")
		a := conditional(o, live)
		if o.Kind == "ServiceAccount" && o.Metadata.Namespace == intent.DefaultWorkloads {
			installer = a
		} else {
			p.remove = append(p.remove, *a)
		}
	}
	if installer == nil {
		return errConcurrent
	}
	p.remove = slices.Insert(p.remove, 0, *installer)
	return nil
}
