package delivery

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func permissionObject(o kubernetes.Object) bool {
	return (o.Kind == "Role" || o.Kind == "RoleBinding") && strings.HasPrefix(o.Metadata.Name, source.PermissionPrefix)
}

func grantObjects(c intent.Config, name, applicationUID string) []kubernetes.Object {
	ns := c.GitOps.SyncNamespace
	role, binding := source.PermissionGrant(ns, name, c.Permissions[name], applicationUID)
	return flux.Owned(c, []kubernetes.Object{
		kubernetes.Resource(rbac, "Role", ns, role.Name, kubernetes.Fields{"rules": role.Rules}),
		kubernetes.Resource(rbac, "RoleBinding", ns, binding.Name, kubernetes.Fields{"roleRef": binding.RoleRef, "subjects": binding.Subjects}),
	})
}

// Resolve only referenced Applications. A recreated object with the same name
// has a different runtime account and cannot use its predecessor's grant.
func (k client) permissionApplications(ctx context.Context) (map[string]string, error) {
	g := k.config.GitOps
	uids := map[string]string{}
	for name, p := range k.config.Permissions {
		a, ok := k.config.Applications[p.Application]
		if !intent.Name(name) || p.Validate() != nil || !ok || !intent.ValidApplication(p.Application, a.Package, a.Version) || a.Digest != "" {
			return nil, fmt.Errorf("invalid Permission %s or referenced Application", name)
		}
		uids[p.Application] = ""
	}
	if len(uids) == 0 || k.uids["Namespace//"+g.WorkloadNamespace] == "" {
		return uids, nil
	}
	var apps []kubernetes.Object
	for _, name := range slices.Sorted(maps.Keys(uids)) {
		apps = append(apps, kubernetes.Resource(intent.LocalAPIVersion, "Application", g.WorkloadNamespace, name, nil))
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
		if !source.SyncedBy(obj, flux.Binding, g.SyncNamespace) {
			return nil, fmt.Errorf("cannot verify Flux ownership of Application %s", name)
		}
		if sameApplication(k.config.Applications[name], source.Application(obj)) {
			uids[name] = field(obj, "metadata", "uid")
		}
	}
	return uids, nil
}

// List both collections, including orphans. A deleted Permission has no
// status to consult, and an alternate binding could inherit a changed Role.
func (k client) planPermissions(ctx context.Context, p *permissionPlan) error {
	ns := k.config.GitOps.SyncNamespace
	names := map[string]bool{}
	for name := range k.config.Permissions {
		names[name] = true
	}
	live := map[string]kubernetes.Fields{}
	if k.uids["Namespace//"+ns] != "" {
		for _, kind := range []string{"Role", "RoleBinding"} {
			items, err := k.list(ctx, rbac, kind, collection(kubernetes.Resource(rbac, kind, ns, "", nil)))
			if err != nil {
				return err
			}
			for _, item := range items {
				id := field(item, "metadata", "name")
				name, ok := strings.CutPrefix(id, source.PermissionPrefix)
				if kind == "RoleBinding" && strings.HasPrefix(field(item, "roleRef", "name"), source.PermissionPrefix) && field(item, "roleRef", "name") != id {
					return errRole
				}
				if !ok {
					continue
				}
				o := kubernetes.Resource(rbac, kind, ns, id, nil)
				item["apiVersion"], item["kind"] = rbac, kind
				if !intent.Name(name) || !sameObject(o, item) || live[key(o)] != nil {
					return errRole
				}
				names[name] = true
				live[key(o)] = item
			}
		}
	}
	apps, err := k.permissionApplications(ctx)
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		uid := apps[k.config.Permissions[name].Application]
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
		p.pending = "Permission " + name + " requires bootstrap after Flux applies Application " + grant.Application
	} else if active && !intent.UUID(applicationUID) {
		return errRole
	}
	objects := grantObjects(k.config, name, applicationUID)
	for _, o := range objects {
		got := live[key(o)]
		k.uids[key(o)] = field(got, "metadata", "uid")
		if got != nil {
			// Inspect every managed field and label before considering a
			// change or removal. Only rules and binding subjects may vary.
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
				app, ok := strings.CutPrefix(field(s, "namespace"), intent.ApplicationPrefix)
				if s["kind"] != "ServiceAccount" || !intent.ValidApplicationAccount(field(s, "name")) || !ok || !intent.Name(app) || intent.BootstrapApplication(app) {
					return errRole
				}
				retargeted = app != grant.Application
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
			if source.PermissionMatches(want, got) && (o.Kind == "Role" || live[key(objects[0])] != nil) {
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
