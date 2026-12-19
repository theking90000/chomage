package observe

import (
	"context"
	"errors"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/networking"
)

// InspectRelayPeer verifies one enrolled boot without requiring unrelated
// hosts (including a failed relay) to answer. Only complete, authorized
// layouts count, even during a partially completed switch.
func InspectRelayPeer(ctx context.Context, c intent.Config, dir, name string, t *intent.Tunnel) (intent.Machine, Access, string, error) {
	var zero intent.Machine
	r, err := inventoryReader(c, dir)
	if err != nil {
		return zero, Access{}, "", err
	}
	defer r.close()
	m, err := inspectMachine(ctx, &memberReader{reader: r}, c, name)
	if err != nil {
		return zero, Access{}, "", err
	}
	ip := talosTarget(c, name)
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
	for _, relay := range t.Members.Relays() {
		if networking.CheckPeersVia(t, name, link.Wireguard.Peers, relay) == nil {
			return m, r.Access, relay, nil
		}
	}
	return zero, Access{}, "", errors.New("live WireGuard peers differ from all authorized relay paths")
}
