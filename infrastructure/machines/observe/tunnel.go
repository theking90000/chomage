package observe

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/networking"
)

var errPreviousPeers = errors.New("the previous WireGuard peer set is still reported")

// Collect only public link status, never the WireGuard configuration.
func checkTunnel(ctx context.Context, r reader, ip string, c intent.Config, name string, links []resource[networking.LinkStatus], previous *intent.Tunnel) (*reconcile.TunnelEvidence, error) {
	t := c.Tunnel
	ep, err := netip.ParseAddrPort(t.Endpoint)
	if err != nil {
		return nil, errShape
	}
	ifaces := make(map[string]networking.LinkStatus, len(links))
	m := c.Machines[name]
	physical := ""
	for _, link := range links {
		ifaces[link.Metadata.ID] = link.Spec
		if strings.ToLower(link.Spec.HardwareAddr) == m.Identity.MAC {
			if physical != "" || link.Spec.OperationalState != "up" || link.Metadata.ID == "wg0" {
				return nil, networking.ErrLinkMismatch
			}
			physical = link.Metadata.ID
		}
	}
	if physical == "" || m.Provisioning != nil && m.Provisioning.Link != physical {
		return nil, networking.ErrLinkMismatch
	}
	raw, err := get[networking.AddressStatus](ctx, r, ip, "AddressStatuses.net.talos.dev")
	if err != nil {
		return nil, err
	}
	addresses := make(map[string]networking.AddressStatus, len(raw))
	physicalIP := false
	for _, a := range raw {
		addresses[a.Metadata.ID] = a.Spec
		p := a.Spec.Address
		if !p.IsValid() || a.Spec.LinkName == "" {
			return nil, errShape
		}
		if p.Addr().String() == m.Address {
			if physicalIP || a.Spec.LinkName != physical || a.Metadata.ID != physical+"/"+a.Spec.Address.String() {
				return nil, networking.ErrLinkMismatch
			}
			physicalIP = true
		}
	}
	if !physicalIP {
		return nil, networking.ErrLinkMismatch
	}
	if err = networking.CheckLink(t.Peers[name], ep.Port(), ifaces, addresses); err != nil {
		return nil, err
	}
	wg := ifaces["wg0"].Wireguard
	evidence := &reconcile.TunnelEvidence{Address: t.Peers[name].Address, PublicKey: wg.PublicKey, ListenPort: wg.ListenPort, PeerCount: len(wg.Peers)}
	if err = networking.CheckPeers(t, name, wg.Peers); err != nil {
		// Compare the very same observation. A second read could hide a
		// conflicting topology seen during the first one.
		if previous != nil && previous != t && networking.CheckPeers(previous, name, wg.Peers) == nil {
			return evidence, errPreviousPeers
		}
		return nil, err
	}
	return evidence, nil
}

func checkListeners(ctx context.Context, r reader, management, node, hostname string) bool {
	type spec struct {
		Name                                                            string
		AdvertisedAddresses, ListenPeerAddresses, ListenClientAddresses []string
		ExtraArgs                                                       map[string]string
	}
	s, e := one[spec](ctx, r, management, "EtcdSpecs.etcd.talos.dev")
	return e == nil && s.Name == hostname && len(s.ExtraArgs) == 0 && slices.Equal(s.AdvertisedAddresses, []string{node}) &&
		slices.Equal(s.ListenPeerAddresses, []string{node}) && slices.Equal(s.ListenClientAddresses, []string{"127.0.0.1", node})
}
