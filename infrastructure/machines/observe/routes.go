package observe

import (
	"context"

	"github.com/theking90000/chomage/infrastructure/machines/internal/clients"
	"github.com/theking90000/chomage/infrastructure/networking"
)

const routeKind = "RouteStatuses.net.talos.dev"

func kernelRoutes(ctx context.Context, r reader, ip string) (map[string]networking.RouteStatus, error) {
	raw, err := r.talos(ctx, ip, "get", routeKind, "--output", "json")
	if err != nil {
		return nil, err
	}
	routes, ok := clients.Resources[networking.RouteStatus](raw, ip, "network", routeKind)
	if !ok || len(routes) == 0 {
		return nil, errShape
	}
	return routes, nil
}
