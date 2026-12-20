package delivery

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Helm owns workloads. Bootstrap only supplies identities, credentials and
// RBAC. Revocations precede new grants, including a change of subject.
type workloadPlan struct {
	remove, apply []action
	pending       string
}

func applicationPulls(o kubernetes.Object) bool {
	return o.Kind == "ServiceAccount" && o.Metadata.Name == intent.ApplicationAccount && strings.HasPrefix(o.Metadata.Namespace, intent.ApplicationPrefix)
}

func (k client) planWorkloads(ctx context.Context) (workloadPlan, error) {
	var p workloadPlan
	names := map[string]bool{}
	for name := range k.config.Applications {
		if !intent.BootstrapApplication(name) {
			names[name] = true
		}
	}
	// Include namespaces from interrupted installations and removed apps.
	items, err := k.list(ctx, "v1", "Namespace", "/api/v1/namespaces?labelSelector="+url.QueryEscape(flux.ApplicationLabel))
	if err != nil {
		return p, err
	}
	for _, ns := range items {
		name := field(ns, "metadata", "labels", flux.ApplicationLabel)
		if !intent.Name(name) || intent.BootstrapApplication(name) || field(ns, "metadata", "name") != intent.ApplicationNamespace(name) || field(ns, "metadata", "labels", flux.InstanceLabel) != k.config.Cluster.Trust.SystemUID {
			return p, fmt.Errorf("unverified application namespace %s", field(ns, "metadata", "name"))
		}
		names[name] = true
	}
	releases := map[string]bool{}
	if len(names) > 0 && k.uids["Namespace//"+k.config.GitOps.WorkloadNamespace] != "" {
		namespace := k.config.GitOps.WorkloadNamespace
		hr := kubernetes.Resource("helm.toolkit.fluxcd.io/v2", "HelmRelease", namespace, "", nil)
		items, err := k.list(ctx, hr.APIVersion, hr.Kind, collection(hr))
		if err != nil {
			return p, err
		}
		for _, item := range items {
			name := field(item, "metadata", "name")
			if !intent.Name(name) || field(item, "metadata", "namespace") != namespace || releases[name] {
				return p, errConcurrent
			}
			installer := field(item, "spec", "serviceAccountName")
			if strings.HasPrefix(installer, intent.ApplicationPrefix) && installer != intent.ApplicationNamespace(name) {
				return p, errRole
			}
			releases[name] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if err := k.planApplication(ctx, name, releases[name], &p); err != nil {
			return p, fmt.Errorf("inspect Application %s, %w", name, err)
		}
	}
	if err := k.planPermissions(ctx, &p); err != nil {
		return p, err
	}
	// Children are rendered after their dependencies and removed first.
	slices.Reverse(p.remove)
	return p, nil
}

func (k client) planApplication(ctx context.Context, name string, released bool, p *workloadPlan) error {
	c := k.config
	app, active := c.Applications[name]
	ref := c.Registries[app.Package.Registry].Credential
	objects := flux.ApplicationResources(c, name, k.registryAuth[ref])
	ns := intent.ApplicationNamespace(name)
	// Observe the optional pull credential even after it is no longer needed.
	if ref == "" {
		objects = append(objects, flux.Owned(c, []kubernetes.Object{flux.PullSecret(ns, nil)})...)
	}
	observed, err := k.readAll(ctx, objects)
	if err != nil {
		return err
	}
	for i, o := range objects {
		k.uids[key(o)] = field(observed[i], "metadata", "uid")
	}
	if _, err := inspect(objects[0], observed[0]); err != nil {
		return err
	}
	if observed[0] != nil {
		for _, kind := range []string{"Role", "RoleBinding"} {
			approved := map[string]string{}
			if uid := k.uids[kind+"/"+ns+"/"+flux.ApplicationInstaller]; uid != "" {
				approved[flux.ApplicationInstaller] = uid
			}
			if err := k.checkInventory(ctx, ns, rbac, kind, approved); err != nil {
				return err
			}
		}
	}
	installer := "ServiceAccount/" + c.GitOps.WorkloadNamespace + "/" + ns
	bound := k.uids["RoleBinding/"+ns+"/"+flux.ApplicationInstaller] != ""
	if !active {
		// Helm needs its original identity to finish uninstalling.
		if released {
			p.pending = "waiting for HelmRelease " + name + " to finish uninstalling before withdrawing the installer"
			return nil
		}
	} else {
		if released && k.uids[installer] == "" {
			return fmt.Errorf("refusing to activate a pre-existing HelmRelease without a verified installer")
		}
		if bound && (k.uids[installer] == "" || k.uids["Role/"+ns+"/"+flux.ApplicationInstaller] == "") {
			return errRole
		}
		if observed[0] != nil && (!bound || k.uids["ServiceAccount/"+ns+"/"+intent.ApplicationAccount] == "") {
			if err := k.checkWorkloads(ctx, ns); err != nil {
				return err
			}
		}
		if !bound && k.uids["Namespace//"+c.GitOps.WorkloadNamespace] != "" {
			if err := k.guardInstaller(ctx, ns); err != nil {
				return err
			}
		}
	}
	for i, o := range objects {
		change, err := inspect(o, observed[i])
		if err != nil {
			return err
		}
		if !active || o.Kind == "Secret" && ref == "" {
			if o.Kind != "Namespace" && observed[i] != nil {
				p.remove = append(p.remove, *conditional(o, observed[i]))
			}
		} else if change != nil {
			p.apply = append(p.apply, *change)
		}
	}
	return nil
}

func (k client) guardInstaller(ctx context.Context, account string) error {
	ns := k.config.GitOps.WorkloadNamespace
	pods, err := k.list(ctx, "v1", "Pod", "/api/v1/namespaces/"+ns+"/pods?fieldSelector=spec.serviceAccountName%3D"+account+"&limit=1")
	if err != nil || len(pods) != 0 {
		return fmt.Errorf("cannot grant installer %s to existing or unverifiable pods", account)
	}
	return nil
}

func (k client) reconcileWorkloads(ctx context.Context, planOnly bool, out *Result) error {
	p, err := k.planWorkloads(ctx)
	if err != nil {
		return err
	}
	for _, a := range p.remove {
		out.Proposed = append(out.Proposed, "remove "+key(a.object))
	}
	for _, a := range p.apply {
		out.Proposed = append(out.Proposed, a.description())
	}
	if planOnly || len(p.remove)+len(p.apply) == 0 {
		out.Pending = p.pending
		return nil
	}
	if err := k.checkSource(ctx); err != nil {
		return err
	}
	for _, a := range p.remove {
		if err := k.withdraw(ctx, a); err != nil {
			return err
		}
		out.Applied = append(out.Applied, "removed "+key(a.object))
	}
	if err := k.checkDispatch(ctx); err != nil {
		return err
	}
	for _, a := range p.apply {
		if err := k.applyOnce(ctx, a); err != nil {
			return err
		}
		out.Applied = append(out.Applied, "verified "+a.description())
	}
	again, err := k.planWorkloads(ctx)
	if err != nil {
		return err
	}
	if len(again.remove)+len(again.apply) != 0 {
		return errConcurrent
	}
	out.Pending = again.pending
	return nil
}
