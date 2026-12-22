package delivery

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Allow adding or withdrawing complete approvals. Changing the source of
// an existing Registry would redirect all its consumers without review.
func checkRegistryChanges(current, desired kubernetes.Fields) error {
	for key, value := range current {
		name := strings.TrimSuffix(key, ".credential")
		r := coreapi.Registry{Repository: field(current, name), Credential: field(current, name+".credential")}
		if !coreapi.Name(name) || !r.Valid() || current[name+".credential"] != r.Credential {
			return errRole
		}
		if next, found := desired[key]; found && next != value {
			return fmt.Errorf("Registry %s has a different approved source, declare a new Registry instead", name)
		}
	}
	return nil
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
