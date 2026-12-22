package observe

import (
	"context"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/networking"
)

// InspectRelayPeer verifies one enrolled boot without requiring unrelated
// hosts (including a failed relay) to answer. Only complete, authorized
// layouts count, even during a partially completed switch.
func InspectRelayPeer(ctx context.Context, c instance.Config, pair *Profiles, name string, t *networkplan.ResolvedNetwork) (coreapi.Machine, Access, string, error) {
	var zero coreapi.Machine
	r, err := inventoryReader(c, pair)
	if err != nil {
		return zero, Access{}, "", err
	}
	defer r.close()
	m, err := inspectMachine(ctx, &memberReader{reader: r}, c, name)
	if err != nil {
		return zero, Access{}, "", err
	}
	ip := c.NodeAddress(name)
	links, err := get[networking.LinkStatus](ctx, r, ip, "links")
	if err != nil {
		return zero, Access{}, "", err
	}
	addrs, err := get[networking.AddressStatus](ctx, r, ip, "AddressStatuses.net.talos.dev")
	if err != nil {
		return zero, Access{}, "", err
	}
	devices := map[string]networking.LinkStatus{}
	addresses := map[string]networking.AddressStatus{}
	for _, item := range links {
		devices[item.Metadata.ID] = item.Spec
	}
	for _, item := range addrs {
		addresses[item.Metadata.ID] = item.Spec
	}
	link := devices[t.LinkName()]
	routes, err := kernelRoutes(ctx, r, ip)
	plan, planErr := networking.Plan(t, name)
	if err != nil || planErr != nil || networking.CheckLink(t, name, plan.ListenPort, devices, addresses) != nil ||
		!networking.RoutesMatch(t, name, link.Index, routes) {
		return zero, Access{}, "", networking.ErrLinkMismatch
	}
	relay, err := networking.ActiveRelay(t, name, link.Wireguard.Peers)
	if err != nil || relay == "" {
		return zero, Access{}, "", networking.ErrLinkMismatch
	}
	return m, r.Access, relay, nil
}
