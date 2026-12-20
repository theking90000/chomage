package delivery

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// Inventory both halves independently so an interrupted install or removal
// cannot strand credentials. Only request registry objects for this instance.
func (k client) retiredRegistries(ctx context.Context) ([]action, error) {
	c := k.config
	ns := c.GitOps.WorkloadNamespace
	if k.uids["Namespace//"+ns] == "" || c.PlatformRef() == "" {
		return nil, nil
	}
	selector := intent.RegistryCredentialLabel + "," + flux.OwnerLabel + "=" + flux.Owner + "," + flux.InstanceLabel + "=" + c.Cluster.Trust.SystemUID
	var retired []action
	for _, list := range []kubernetes.Object{
		kubernetes.Resource("v1", "Secret", ns, "", nil),
		kubernetes.Resource("source.toolkit.fluxcd.io/v1", "HelmRepository", ns, "", nil),
	} {
		items, err := k.list(ctx, list.APIVersion, list.Kind, collection(list)+"?labelSelector="+url.QueryEscape(selector))
		if err != nil {
			return nil, err
		}
		for _, live := range items {
			name := field(live, "metadata", "name")
			ref := field(live, "metadata", "labels", intent.RegistryCredentialLabel)
			if list.Kind == "Secret" {
				var ok bool
				name, ok = strings.CutPrefix(name, intent.ChartSecret(""))
				if !ok || !intent.Name(ref) {
					return nil, errRole
				}
			}
			if _, active := c.Registries[name]; active {
				continue
			}
			if !intent.Name(name) {
				return nil, errRole
			}
			var o kubernetes.Object
			if list.Kind == "Secret" {
				o = flux.ChartCredential(ns, name, ref, nil)
				o.Fields["data"] = kubernetes.Fields{".dockerconfigjson": field(live, "data", ".dockerconfigjson")}
			} else {
				repo, ok := strings.CutPrefix(field(live, "spec", "url"), "oci://")
				r := intent.Registry{Repository: repo, Credential: ref}
				if !ok || !r.Valid() {
					return nil, errRole
				}
				o = flux.ChartSource(ns, name, r)
			}
			o = flux.Owned(c, []kubernetes.Object{o})[0]
			live["kind"], live["apiVersion"] = list.Kind, list.APIVersion
			if change, err := inspect(o, live); err != nil || change != nil {
				return nil, fmt.Errorf("cannot verify obsolete %s", key(o))
			}
			k.uids[key(o)] = field(live, "metadata", "uid")
			retired = append(retired, *conditional(o, live))
		}
	}
	return retired, nil
}
