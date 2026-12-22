package delivery

import (
	"context"
	"errors"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/core/definitions"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

// The CLI needs a live schema only for an explicit editor Permission.
// The cluster owns all workload and resource synchronization grants.
func (k client) permissionCatalog(ctx context.Context) (*catalog.Catalog, error) {
	get := func(ctx context.Context, api, kind, namespace, name string) (map[string]any, error) {
		o := kubernetes.Resource(api, kind, namespace, name, nil)
		if kind == "ConfigMap" {
			live, err := k.stable(ctx, o)
			if err != nil {
				return nil, err
			}
			for _, want := range k.desired() {
				if key(want) == key(o) {
					if change, err := compareObject(k.config, want, live); err != nil {
						return nil, err
					} else if change != nil {
						return nil, errPendingRegistry
					}
					return live, nil
				}
			}
			return nil, errConcurrent
		}
		return k.get(ctx, o)
	}
	list := func(ctx context.Context, api, kind, namespace string) ([]map[string]any, error) {
		if kind != "Application" || namespace != coreapi.DefaultWorkloads {
			return nil, errConcurrent
		}
		apps, err := k.list(ctx, api, kind, collection(kubernetes.Resource(api, kind, namespace, "", nil)))
		if err != nil {
			return nil, err
		}
		for _, app := range apps {
			name := field(app, "metadata", "name")
			if !source.SyncedBy(app, flux.Binding, coreapi.DefaultSync) || !source.SameApplication(k.config.Applications[name], source.Application(app)) {
				return nil, errConcurrent
			}
			app["apiVersion"], app["kind"] = api, kind
		}
		return apps, nil
	}
	selected, err := definitions.Discover(ctx, intent.DistributionCatalog(), get, list)
	if errors.Is(err, errPendingRegistry) {
		return intent.DistributionCatalog(), err
	}
	return selected, err
}

var errPendingRegistry = errors.New("waiting for Registry approvals")
