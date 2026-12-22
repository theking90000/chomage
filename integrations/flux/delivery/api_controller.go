package delivery

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const apiControllerPrefix = "chomage-api-"

func apiControllerObject(o kubernetes.Object) bool {
	return (o.Kind == "Role" || o.Kind == "RoleBinding") && o.Metadata.Namespace == intent.DefaultWorkloads && (strings.HasPrefix(o.Metadata.Name, apiControllerPrefix) || o.Metadata.Name == flux.ExtensionReconciler)
}

// A controller may observe its own resources and report their status. The
// installer and the workload never receive write access to declaration specs.
func (k client) planAPIControllers(apps map[string]string, live map[string]kubernetes.Fields, p *permissionPlan) error {
	type fields = kubernetes.Fields
	names := map[string]bool{}
	if k.extensions == nil {
		return nil
	}
	var syncRules []fields
	for _, item := range live {
		if field(item, "metadata", "namespace") == intent.DefaultWorkloads {
			if name, ok := strings.CutPrefix(field(item, "metadata", "name"), apiControllerPrefix); ok {
				names[name] = true
			}
		}
	}
	rules := map[string][]fields{}
	for _, d := range k.extensions.ApplicationDefinitions() {
		group, plural := []string{d.Spec.Group}, d.Spec.Names.Plural
		syncRules = append(syncRules, extensionRule(d.Spec.Group, plural))
		if k.config.Applications[d.Application].Namespace != intent.IsolatedNamespace {
			continue
		}
		names[d.Application] = true
		rules[d.Application] = append(rules[d.Application], fields{"apiGroups": group, "resources": []string{plural}, "verbs": []string{"get", "list", "watch"}})
		if sub := d.Spec.Versions[0].Subresources; sub != nil && sub.Status != nil {
			rules[d.Application] = append(rules[d.Application], fields{"apiGroups": group, "resources": []string{plural + "/status"}, "verbs": []string{"get", "patch", "update"}})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		id, uid := apiControllerPrefix+name, apps[name]
		active := len(rules[name]) != 0
		if active && uid != "" && !intent.UUID(uid) {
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
			return fmt.Errorf("inspect Application %s, %w", name, err)
		}
	}
	role, binding := extensionGrant(syncRules)
	if k.awaitingPrune && live[key(role)] != nil && live[key(binding)] != nil {
		// Keep the previous exact rules until Flux has pruned declarations
		// removed in this revision. New kinds may need access in the same pass.
		previous, _ := live[key(role)]["rules"].([]any)
		for _, raw := range previous {
			rule, _ := raw.(fields)
			groups, _ := rule["apiGroups"].([]any)
			resources, _ := rule["resources"].([]any)
			if len(groups) != 1 || len(resources) != 1 {
				return errRole
			}
			group, _ := groups[0].(string)
			resource, _ := resources[0].(string)
			old := extensionRule(group, resource)
			if !catalog.ExternalGroup(group) || len(validation.IsDNS1035Label(resource)) != 0 || !reflect.DeepEqual(rule, old) {
				return errRole
			}
			if !slices.ContainsFunc(syncRules, func(r fields) bool { return reflect.DeepEqual(r, old) }) {
				syncRules = append(syncRules, old)
			}
		}
		role, binding = extensionGrant(syncRules)
	}
	return k.planGrantObjects(flux.Owned(k.config, []kubernetes.Object{role, binding}), len(syncRules) != 0, false, live, p)
}

func extensionRule(group, resource string) kubernetes.Fields {
	return kubernetes.Fields{"apiGroups": []any{group}, "resources": []any{resource}, "verbs": []any{"get", "list", "watch", "create", "patch", "update", "delete"}}
}

func extensionGrant(rules []kubernetes.Fields) (kubernetes.Object, kubernetes.Object) {
	const id = flux.ExtensionReconciler
	return kubernetes.Resource(rbac, "Role", intent.DefaultWorkloads, id, kubernetes.Fields{"rules": rules}),
		kubernetes.Resource(rbac, "RoleBinding", intent.DefaultWorkloads, id, kubernetes.Fields{
			"roleRef":  userRoleRef("Role", id),
			"subjects": []kubernetes.Fields{{"kind": "ServiceAccount", "namespace": intent.DefaultSync, "name": id}},
		})
}
