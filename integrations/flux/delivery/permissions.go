package delivery

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func permissionObject(o kubernetes.Object) bool {
	return (o.Kind == "Role" || o.Kind == "RoleBinding") && strings.HasPrefix(o.Metadata.Name, source.PermissionPrefix)
}

func grantObjects(c instance.Config, name, applicationUID string) []kubernetes.Object {
	ns := coreapi.DefaultSync
	role, binding := source.PermissionGrant(ns, name, c.Permissions[name], applicationUID)
	return flux.Owned(c, []kubernetes.Object{
		kubernetes.Resource(rbac, "Role", ns, role.Name, kubernetes.Fields{"rules": role.Rules}),
		kubernetes.Resource(rbac, "RoleBinding", ns, binding.Name, kubernetes.Fields{"roleRef": binding.RoleRef, "subjects": binding.Subjects}),
	})
}

// Resolve only isolated Applications. A recreated object with the same name
// has a different runtime account and cannot use its predecessor's grant.
func (k client) permissionApplications(ctx context.Context) (map[string]string, error) {
	uids := map[string]string{}
	for name, p := range k.config.Permissions {
		a, ok := k.config.Applications[p.Application]
		if !coreapi.Name(name) || p.ValidateDeclaration(distribution.Catalog()) != nil ||
			!ok || !coreapi.ValidApplication(p.Application, a.Package, a.Version) ||
			a.Namespace != coreapi.IsolatedNamespace || a.Digest != "" && !coreapi.Digest(a.Digest) {
			return nil, fmt.Errorf("invalid Permission %s or referenced Application", name)
		}
		uids[p.Application] = ""
	}
	if len(uids) == 0 || k.uids["Namespace//"+coreapi.DefaultWorkloads] == "" {
		return uids, nil
	}
	var apps []kubernetes.Object
	for _, name := range slices.Sorted(maps.Keys(uids)) {
		apps = append(apps, kubernetes.Resource(distribution.APIVersion("Application"), "Application", coreapi.DefaultWorkloads, name, nil))
	}
	live, err := k.readAll(ctx, apps)
	if apierrors.IsNotFound(err) {
		// Initial plan before Flux has installed the Application API.
		return uids, nil
	}
	if err != nil {
		return nil, err
	}
	for i, obj := range live {
		name := apps[i].Metadata.Name
		if obj == nil {
			continue
		}
		if !source.SyncedBy(obj, flux.Binding, coreapi.DefaultSync) {
			return nil, fmt.Errorf("cannot verify Flux ownership of Application %s", name)
		}
		if source.SameApplication(k.config.Applications[name], source.Application(obj)) {
			uids[name] = field(obj, "metadata", "uid")
		}
	}
	return uids, nil
}

// Read grants at both scopes so removing the last declaration
// also removes its grants. Any other binding to a managed Role could inherit
// a later change, even if the Role is currently absent.
func (k client) grantInventory(ctx context.Context) (map[string]kubernetes.Fields, error) {
	live := map[string]kubernetes.Fields{}
	for _, kind := range []string{"Role", "RoleBinding", "ClusterRoleBinding"} {
		items, err := k.list(ctx, rbac, kind, collection(kubernetes.Resource(rbac, kind, "", "", nil)))
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			ns, id := field(item, "metadata", "namespace"), field(item, "metadata", "name")
			ref := field(item, "roleRef", "name")
			if kind == "RoleBinding" && ref != id && (strings.HasPrefix(ref, accessPrefix) ||
				ns == coreapi.DefaultWorkloads && strings.HasPrefix(ref, flux.RuntimeGrantPrefix) ||
				ns == coreapi.DefaultSync && strings.HasPrefix(ref, source.PermissionPrefix)) {
				return nil, fmt.Errorf("unexpected RoleBinding %s/%s references managed role %s", ns, id, ref)
			}
			if kind == "RoleBinding" && workloadInstaller(ns) && ref == coreapi.ApplicationInstaller && id != ref {
				return nil, fmt.Errorf("unexpected binding to installer Role in %s", ns)
			}
			if kind != "Role" {
				if !publisherSubjects(item) {
					return nil, errRole
				}
				subjects, _ := item["subjects"].([]any)
				for _, subject := range subjects {
					s, _ := subject.(kubernetes.Fields)
					name := field(s, "name")
					if s["kind"] == "Group" && name == "system:serviceaccounts:"+coreapi.DefaultWorkloads {
						return nil, errRole
					}
					if s["kind"] == "User" && strings.HasPrefix(name, "system:serviceaccount:"+coreapi.DefaultWorkloads+":") && workloadInstaller(strings.TrimPrefix(name, "system:serviceaccount:"+coreapi.DefaultWorkloads+":")) {
						return nil, errRole
					}
					if s["kind"] == "ServiceAccount" && (s["namespace"] == coreapi.DefaultWorkloads || (s["namespace"] == nil && ns == coreapi.DefaultWorkloads)) && workloadInstaller(name) && (name != ns || id != coreapi.ApplicationInstaller) {
						return nil, fmt.Errorf("unauthorized binding for installer %s", name)
					}
				}
			}
			name, ok := strings.CutPrefix(id, accessPrefix)
			if id == formerProvisioner && (kind == "RoleBinding" && ns == coreapi.DefaultWorkloads || kind == "ClusterRoleBinding" && ns == "") {
				name, ok = id, true
			}

			if !ok && ns == coreapi.DefaultWorkloads {
				name, ok = strings.CutPrefix(id, flux.RuntimeGrantPrefix)
			}
			if !ok && ns == coreapi.DefaultSync {
				name, ok = strings.CutPrefix(id, source.PermissionPrefix)
			}
			publisher := kind == "ClusterRoleBinding" && coreapi.ValidPublisher(id)
			if !ok && !publisher {
				continue
			}
			o := kubernetes.Resource(rbac, kind, ns, id, nil)
			if item["apiVersion"] != nil && item["apiVersion"] != rbac || item["kind"] != nil && item["kind"] != kind {
				return nil, errRole
			}
			item["apiVersion"], item["kind"] = rbac, kind
			if (ns == "") != (kind == "ClusterRoleBinding") || !publisher && !coreapi.Name(name) || !sameObject(o, item) || live[key(o)] != nil {
				return nil, fmt.Errorf("unverified %s identity", key(o))
			}
			live[key(o)] = item
		}
	}
	return live, nil
}

func (k client) planPermissions(ctx context.Context, p *permissionPlan) error {
	live, err := k.grantInventory(ctx)
	if err != nil {
		return err
	}
	if k.config.PlatformRef() != "" {
		if err := k.retirePublishers(ctx, live, p); err != nil {
			return err
		}
		if err := k.retireProvisioner(ctx, live, p); err != nil || len(p.pending) != 0 {
			return err
		}
	}
	if distribution.Includes("editor") {
		if err := k.planEditorGrants(ctx, live, p); err != nil {
			return err
		}
	}
	if err := k.planKubernetesAccess(ctx, live, p); err != nil {
		return err
	}
	return k.planRuntimeAccess(ctx, live, p, false)
}

func (k client) planEditorGrants(ctx context.Context, live map[string]kubernetes.Fields, p *permissionPlan) error {
	names := map[string]bool{}
	for name := range k.config.Permissions {
		names[name] = true
	}
	for _, item := range live {
		if name, ok := strings.CutPrefix(field(item, "metadata", "name"), source.PermissionPrefix); ok {
			names[name] = true
		}
	}
	apps, err := k.permissionApplications(ctx)
	if err != nil {
		return err
	}
	var selected *catalog.Catalog
	var discoveryErr error
	for _, name := range slices.Sorted(maps.Keys(names)) {
		uid := apps[k.config.Permissions[name].Application]
		if grant, ok := k.config.Permissions[name]; ok && grant.ValidateGrant(distribution.Catalog()) != nil {
			if uid != "" && selected == nil && k.uids["ConfigMap/"+coreapi.DefaultWorkloads+"/"+coreapi.RegistryApprovals] != "" {
				selected, discoveryErr = k.permissionCatalog(ctx)
				if selected == nil {
					return discoveryErr
				}
			}
			if selected == nil || discoveryErr != nil && grant.ValidateGrant(selected) != nil {
				p.pending = append(p.pending, "Waiting for the Application and resource definitions used by Permission/"+name)
				if err := k.planGrantObjects(grantObjects(k.config, name, uid), true, true, live, p); err != nil {
					return err
				}
				continue
			}
			if err := grant.ValidateGrant(selected); err != nil {
				return fmt.Errorf("Permission %s, %w", name, err)
			}
		}
		if err := k.planGrant(name, uid, live, p); err != nil {
			return fmt.Errorf("inspect Permission %s, %w", name, err)
		}
	}
	return nil
}

func (k client) planGrant(name, applicationUID string, live map[string]kubernetes.Fields, p *permissionPlan) error {
	grant, active := k.config.Permissions[name]
	pending := active && applicationUID == ""
	if pending {
		p.pending = append(p.pending, "Run chomage to reconcile Permission/"+name+" after Flux applies Application/"+grant.Application)
	} else if active && !coreapi.UUID(applicationUID) {
		return errRole
	}
	return k.planGrantObjects(grantObjects(k.config, name, applicationUID), active, pending, live, p)
}

func (k client) planGrantObjects(objects []kubernetes.Object, active, pending bool, live map[string]kubernetes.Fields, p *permissionPlan) error {
	for _, o := range objects {
		got := live[key(o)]
		k.uids[key(o)] = field(got, "metadata", "uid")
		if got != nil {
			// Inspect every managed field and label before considering a
			// change or removal. Bindings with a changed subject or role must be replaced.
			retargeted := false
			previous := o
			previous.Fields = maps.Clone(o.Fields)
			if o.Kind == "Role" {
				previous.Fields["rules"] = got["rules"]
			} else {
				subjects, _ := got["subjects"].([]any)
				if len(subjects) != 1 {
					return errRole
				}
				s, _ := subjects[0].(kubernetes.Fields)
				if name, editor := strings.CutPrefix(o.Metadata.Name, source.PermissionPrefix); editor {
					app, ok := strings.CutPrefix(field(s, "namespace"), coreapi.ApplicationPrefix)
					if s["kind"] != "ServiceAccount" || !coreapi.ValidApplicationAccount(field(s, "name")) || !ok || !coreapi.Name(app) || app == coreapi.PlatformName {
						return errRole
					}
					retargeted = app != k.config.Permissions[name].Application
				} else if !validUserSubject(s) {
					return errRole
				}
				if o.Kind == "ClusterRoleBinding" {
					role := field(got, "roleRef", "name")
					if !coreapi.ValidClusterRole(role) {
						return errRole
					}
					previous.Fields["roleRef"] = userRoleRef("ClusterRole", role)
				}
				previous.Fields["subjects"] = subjects
			}
			if change, err := inspect(previous, got); err != nil || change != nil {
				return errRole
			}
			if !active || pending {
				// Changing the target withdraws the previous application's
				// access even while the new application is still missing.
				if !active || retargeted {
					p.remove = append(p.remove, *conditional(o, got))
				}
				continue
			}
			want, err := declared(o)
			if err != nil {
				return err
			}
			if source.PermissionMatches(want, got) && (o.Kind != "RoleBinding" || live[key(objects[0])] != nil) {
				continue
			}
			// A new subject must never receive the old rules, or vice versa.
			// Remove the binding before replacing a missing Role or retargeting it.
			if o.Kind == "Role" {
				a, err := compareObject(k.config, o, got)
				if err != nil || a == nil {
					return errRole
				}
				p.apply = append(p.apply, *a)
				continue
			}
			p.remove = append(p.remove, *conditional(o, got))
		}
		if active && !pending {
			p.apply = append(p.apply, action{object: o, create: true})
		}
	}
	return nil
}
