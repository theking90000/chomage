package observe

import (
	"context"
	"slices"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/networking"
)

// Collect only public network status, never the WireGuard configuration.
func (node *talosNode) checkTunnel(ctx context.Context, r reader, ip string, c intent.Config, name string, links []resource[networking.LinkStatus], previous *intent.Tunnel, routes map[string]networking.RouteStatus) error {
	t := c.Tunnel
	plan, err := networking.Plan(t, name)
	if err != nil {
		return errShape
	}
	ifaces := make(map[string]networking.LinkStatus, len(links))
	m := c.Machines[name]
	physical := ""
	for _, link := range links {
		ifaces[link.Metadata.ID] = link.Spec
		if strings.ToLower(link.Spec.HardwareAddr) == m.Identity.MAC {
			if physical != "" || link.Spec.OperationalState != "up" || link.Metadata.ID == "wg0" {
				return networking.ErrLinkMismatch
			}
			physical = link.Metadata.ID
		}
	}
	if physical == "" || m.Uplink() != "" && m.Uplink() != physical {
		return networking.ErrLinkMismatch
	}
	raw, err := get[networking.AddressStatus](ctx, r, ip, "AddressStatuses.net.talos.dev")
	if err != nil {
		return err
	}
	addresses := make(map[string]networking.AddressStatus, len(raw))
	physicalIP := false
	for _, a := range raw {
		addresses[a.Metadata.ID] = a.Spec
		p := a.Spec.Address
		if !p.IsValid() || a.Spec.LinkName == "" {
			return errShape
		}
		if p.Addr().String() == m.Address {
			if physicalIP || a.Spec.LinkName != physical || a.Metadata.ID != physical+"/"+a.Spec.Address.String() {
				return networking.ErrLinkMismatch
			}
			physicalIP = true
		}
	}
	if !physicalIP {
		return networking.ErrLinkMismatch
	}
	// The recovery socket must already be reachable. For an enrolled
	// worker, verify the live port against stored config before editing it.
	port := plan.ListenPort
	if live := ifaces["wg0"].Wireguard; live != nil && !t.RecoveryEndpoint(name) && t.Operator != nil && (previous == nil || previous == t) {
		if !intent.TunnelUDPPort(int(live.ListenPort)) || live.ListenPort == 4789 {
			return networking.ErrLinkMismatch
		}
		port = live.ListenPort
	}
	if err = networking.CheckLink(t, name, port, ifaces, addresses); err != nil {
		return err
	}
	wg := ifaces["wg0"].Wireguard
	// The link and route controllers publish independently. During the
	// approved extension only, each snapshot can match either complete
	// topology. A mixed pair still requires another verified observation.
	extending := previous != nil && previous != t
	// A member extension never enrolls, removes or rotates the operator.
	if extending && ((t.Operator == nil) != (previous.Operator == nil) ||
		t.Operator != nil && *t.Operator != *previous.Operator) {
		return networking.ErrLinkMismatch
	}
	if routes == nil {
		routes, err = kernelRoutes(ctx, r, ip)
	}
	if err != nil {
		return err
	}
	var drift *networking.WireGuard
	if err = networking.CheckPeers(t, name, wg.Peers); (err != nil || port != plan.ListenPort) && !extending && t.Operator != nil {
		drift, err = networking.ObservedWireGuard(t, name, ifaces["wg0"], routes)
		if err != nil {
			return err
		}
	} else if err != nil {
		if !extending || networking.CheckPeers(previous, name, wg.Peers) != nil {
			return err
		}
		node.previousPeers = true
	}
	index := ifaces["wg0"].Index
	if drift == nil && !networking.RoutesMatch(t, name, index, routes) {
		if !extending || !networking.RoutesMatch(previous, name, index, routes) {
			return networking.ErrLinkMismatch
		}
		node.previousRoutes = true
	}
	node.machine.Tunnel = &reconcile.TunnelEvidence{Previous: drift, Address: t.Peers[name].Address, PublicKey: wg.PublicKey, ListenPort: wg.ListenPort, PeerCount: len(wg.Peers)}
	// Local LAN advertisements affect forwarding rules even when the
	// kernel's peer list is unchanged. Check stored policy for these hosts.
	evidence := node.machine.Tunnel
	for _, other := range c.Additional {
		if _, ok := other.Peers[name]; !ok {
			continue
		}
		evidence.Additional = true
		device := other.LinkName()
		link := ifaces[device]
		want, e := networking.Plan(other, name)
		if e != nil || networking.CheckLink(other, name, want.ListenPort, ifaces, addresses) != nil ||
			networking.CheckPeers(other, name, link.Wireguard.Peers) != nil || !networking.RoutesMatch(other, name, link.Index, routes) {
			evidence.AdditionalDrift = true
		}
		delete(ifaces, device)
	}
	for link := range ifaces {
		if intent.AdditionalLink(link) {
			evidence.Additional, evidence.AdditionalDrift = true, true
		}
	}
	if t.RecoveryEndpoint(name) {
		node.machine.Tunnel.OperatorKey = t.Operator.PublicKey
		node.machine.Tunnel.OperatorAddress = t.Operator.Address
	}
	return nil
}

func checkListeners(ctx context.Context, r reader, target, node, hostname string) bool {
	type spec struct {
		Name                                                            string
		AdvertisedAddresses, ListenPeerAddresses, ListenClientAddresses []string
		ExtraArgs                                                       map[string]string
	}
	s, e := one[spec](ctx, r, target, "EtcdSpecs.etcd.talos.dev")
	return e == nil && s.Name == hostname && len(s.ExtraArgs) == 0 && slices.Equal(s.AdvertisedAddresses, []string{node}) &&
		slices.Equal(s.ListenPeerAddresses, []string{node}) && slices.Equal(s.ListenClientAddresses, []string{"127.0.0.1", node})
}
