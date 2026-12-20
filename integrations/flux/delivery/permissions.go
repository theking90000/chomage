package delivery

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func permissionObject(o kubernetes.Object) bool {
	return (o.Kind == "Role" || o.Kind == "RoleBinding") && strings.HasPrefix(o.Metadata.Name, source.PermissionPrefix)
}

func grantObjects(c intent.Config, name string) []kubernetes.Object {
	ns := c.GitOps.SyncNamespace
	role, binding := source.PermissionGrant(ns, name, c.Permissions[name])
	return flux.Owned(c, []kubernetes.Object{
		kubernetes.Resource(rbac, "Role", ns, role.Name, kubernetes.Fields{"rules": role.Rules}),
		kubernetes.Resource(rbac, "RoleBinding", ns, binding.Name, kubernetes.Fields{"roleRef": binding.RoleRef, "subjects": binding.Subjects}),
	})
}

// List both collections, including orphans. A deleted Permission has no
// status to consult, and an alternate binding could inherit a changed Role.
func (k client) planPermissions(ctx context.Context, p *workloadPlan) error {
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
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if err := k.planGrant(name, live, p); err != nil {
			return fmt.Errorf("inspect Permission %s, %w", name, err)
		}
	}
	return nil
}

func (k client) planGrant(name string, live map[string]kubernetes.Fields, p *workloadPlan) error {
	_, active := k.config.Permissions[name]
	objects := grantObjects(k.config, name)
	for _, o := range objects {
		got := live[key(o)]
		k.uids[key(o)] = field(got, "metadata", "uid")
		if got != nil {
			// Inspect every managed field and label before considering a
			// change or removal. Only rules and binding subjects may vary.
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
				if s["kind"] != "ServiceAccount" || s["name"] != intent.ApplicationAccount || !strings.HasPrefix(field(s, "namespace"), intent.ApplicationPrefix) {
					return errRole
				}
				previous.Fields["subjects"] = subjects
			}
			if change, err := inspect(previous, got); err != nil || change != nil {
				return errRole
			}
			if !active {
				p.remove = append(p.remove, *conditional(o, got))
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
		if active {
			p.apply = append(p.apply, action{object: o, create: true})
		}
	}
	return nil
}
