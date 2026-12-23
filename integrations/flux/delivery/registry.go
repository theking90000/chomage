package delivery

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/catalog"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Allow adding or withdrawing complete approvals. Changing the source of
// an existing Registry would redirect all its consumers without review.
func checkRegistryChanges(current, desired kubernetes.Fields) error {
	verified := kubernetes.Fields{}
	for name := range current {
		if !coreapi.Name(name) {
			continue
		}
		r := coreapi.Registry{Repository: field(current, name), Credential: field(current, name+".credential")}
		if raw := field(current, name+".apiGroups"); raw != "" && json.Unmarshal([]byte(raw), &r.APIGroups) != nil {
			return errRole
		}
		if !r.Valid() {
			return errRole
		}
		for key, value := range r.Approval(name) {
			if previous := verified[key]; previous != nil && previous != value {
				return errRole
			}
			verified[key] = value
		}
		if desired[name] != nil && (desired[name] != r.Repository || desired[name+".credential"] != r.Credential) {
			return fmt.Errorf("Registry %s has a different approved source, declare a new Registry instead", name)
		}
		for group := range r.APIGroups {
			key := coreapi.GroupApprovalPrefix + group
			if desired[key] != nil && desired[key] != verified[key] {
				return fmt.Errorf("withdraw the previous delegation of %s before changing publisher", group)
			}
		}
	}
	if !reflect.DeepEqual(current, verified) {
		return errRole
	}
	return nil
}

// Report the effect of this approval, including withdrawal.
func (a action) delegations() (added, removed map[string]string) {
	if a.object.Kind != "ConfigMap" || a.object.Metadata.Name != coreapi.RegistryApprovals {
		return nil, nil
	}
	difference := func(data, other kubernetes.Fields) map[string]string {
		result := map[string]string{}
		for key := range data {
			group, ok := strings.CutPrefix(key, coreapi.GroupApprovalPrefix)
			if !ok || !catalog.DelegatableGroup(group) || other[key] == data[key] {
				continue
			}
			id := field(data, key)
			result[group] = "Registry/" + field(data, id+".registry") + " " + field(data, id+".url")
		}
		return result
	}
	next := child(a.object.Fields, "data")
	return difference(next, a.previousApproval), difference(a.previousApproval, next)
}

func (a action) delegationReview() string {
	added, removed := a.delegations()
	var changes []string
	for _, group := range slices.Sorted(maps.Keys(removed)) {
		changes = append(changes, "withdraw "+group+" from "+removed[group])
	}
	for _, group := range slices.Sorted(maps.Keys(added)) {
		changes = append(changes, "delegate "+group+" to "+added[group])
	}
	return strings.Join(changes, ", ")
}

// Inspect the whole group, including other kinds and retained definitions.
// Check both when planning and just before activating the approval.
func (k client) unusedGroups(ctx context.Context, a action) error {
	added, _ := a.delegations()
	if len(added) == 0 {
		return nil
	}
	checks := []struct{ api, kind, path string }{
		{"apiextensions.k8s.io/v1", "CustomResourceDefinition", "customresourcedefinitions"},
		{"apiregistration.k8s.io/v1", "APIService", "apiservices"},
	}
	return kubernetes.Parallel(ctx, len(checks), func(i int) error {
		check := checks[i]
		objects, err := k.list(ctx, check.api, check.kind, "/apis/"+check.api+"/"+check.path)
		if err != nil {
			return fmt.Errorf("cannot verify unclaimed API groups, %w", err)
		}
		for _, object := range objects {
			group := field(object, "spec", "group")
			name := field(object, "metadata", "name")
			if name == "" || group == "" && !(check.kind == "APIService" && name == "v1.") {
				return errRole
			}
			if added[group] != "" {
				return fmt.Errorf("cannot delegate %s, inspect the existing %s/%s", group, check.kind, name)
			}
		}
		return nil
	})
}

// Inventory credentials independently so an interrupted removal can resume.
func (k client) retiredRegistries(ctx context.Context) ([]action, error) {
	c := k.config
	ns := coreapi.DefaultWorkloads
	if k.uids["Namespace//"+ns] == "" || c.PlatformRef() == "" {
		return nil, nil
	}
	selector := coreapi.RegistryCredentialLabel + "," + flux.OwnerLabel + "=" + flux.Owner + "," + flux.InstanceLabel + "=" + c.Cluster.Trust.SystemUID
	var retired []action
	list := kubernetes.Resource("v1", "Secret", ns, "", nil)
	items, err := k.list(ctx, list.APIVersion, list.Kind, collection(list)+"?labelSelector="+url.QueryEscape(selector))
	if err != nil {
		return nil, err
	}
	for _, live := range items {
		name, ok := strings.CutPrefix(field(live, "metadata", "name"), coreapi.ChartSecret(""))
		ref := field(live, "metadata", "labels", coreapi.RegistryCredentialLabel)
		if !ok || !coreapi.Name(name) || !coreapi.Name(ref) {
			return nil, errRole
		}
		if _, active := c.Registries[name]; active {
			continue
		}
		o := flux.ChartCredential(ns, name, ref, nil)
		o.Fields["data"] = kubernetes.Fields{".dockerconfigjson": field(live, "data", ".dockerconfigjson")}
		o = flux.Owned(c, []kubernetes.Object{o})[0]
		live["kind"], live["apiVersion"] = list.Kind, list.APIVersion
		if change, err := inspect(o, live); err != nil || change != nil {
			return nil, fmt.Errorf("cannot verify obsolete %s", key(o))
		}
		k.uids[key(o)] = field(live, "metadata", "uid")
		retired = append(retired, *conditional(o, live))
	}
	return retired, nil
}
