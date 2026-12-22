package delivery

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const apiControllerPrefix = "chomage-api-"

func apiControllerObject(o kubernetes.Object) bool {
	return (o.Kind == "Role" || o.Kind == "RoleBinding") && o.Metadata.Namespace == intent.DefaultWorkloads && strings.HasPrefix(o.Metadata.Name, apiControllerPrefix)
}

// A controller may observe its own resources and report their status. The
// installer and the workload never receive write access to declaration specs.
func (k client) planAPIControllers(apps map[string]string, live map[string]kubernetes.Fields, p *permissionPlan) error {
	type fields = kubernetes.Fields
	names := map[string]bool{}
	for name, api := range k.config.ApplicationAPIs {
		if api.Controller {
			names[name] = true
		}
	}
	for _, item := range live {
		if field(item, "metadata", "namespace") == intent.DefaultWorkloads {
			if name, ok := strings.CutPrefix(field(item, "metadata", "name"), apiControllerPrefix); ok {
				names[name] = true
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	selected := k.config.Catalog()
	if selected == nil {
		return errRole
	}
	rules := map[string][]fields{}
	for _, d := range selected.ApplicationDefinitions() {
		group, plural := []string{d.Spec.Group}, d.Spec.Names.Plural
		rules[d.Application] = append(rules[d.Application], fields{"apiGroups": group, "resources": []string{plural}, "verbs": []string{"get", "list", "watch"}})
		if sub := d.Spec.Versions[0].Subresources; sub != nil && sub.Status != nil {
			rules[d.Application] = append(rules[d.Application], fields{"apiGroups": group, "resources": []string{plural + "/status"}, "verbs": []string{"get", "patch", "update"}})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		id, uid := apiControllerPrefix+name, apps[name]
		active := k.config.ApplicationAPIs[name].Controller
		if active && (k.config.Applications[name].Namespace != intent.IsolatedNamespace || len(rules[name]) == 0 || uid != "" && !intent.UUID(uid)) {
			return errRole
		}
		if active && uid == "" {
			p.pending = append(p.pending, "Run chomage after Flux applies Application/"+name+" to grant controller access")
		}
		objects := flux.Owned(k.config, []kubernetes.Object{
			kubernetes.Resource(rbac, "Role", intent.DefaultWorkloads, id, fields{"rules": rules[name]}),
			kubernetes.Resource(rbac, "RoleBinding", intent.DefaultWorkloads, id, fields{
				"roleRef":  userRoleRef("Role", id),
				"subjects": []fields{{"kind": "ServiceAccount", "namespace": intent.ApplicationNamespace(name), "name": intent.ApplicationAccount(uid)}},
			}),
		})
		if err := k.planGrantObjects(objects, active && uid != "", false, live, p); err != nil {
			return fmt.Errorf("inspect ApplicationAPI %s, %w", name, err)
		}
	}
	return nil
}
