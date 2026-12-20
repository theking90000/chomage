package commission

import (
	"errors"
	"fmt"

	"github.com/theking90000/chomage/infrastructure/networking"
)

func (s *session) network() error {
	m := s.m
	ifaces, err := list[networking.LinkStatus](s, links)
	if err != nil {
		return err
	}
	physical, err := networking.PhysicalUplink(ifaces, m.Identity.MAC, m.Uplink())
	if err != nil {
		return fmt.Errorf("%w, uplink", ErrIdentity)
	}
	addresses, err := list[networking.AddressStatus](s, addrs)
	if err != nil {
		return err
	}
	matches := 0
	for id, a := range addresses {
		if !a.Address.IsValid() || a.LinkName == "" {
			return ErrEvidence
		}
		if a.Address.Addr().String() == m.Address {
			if a.LinkName != physical || id != a.LinkName+"/"+a.Address.String() {
				return ErrIdentity
			}
			matches++
		}
	}
	if matches != 1 {
		return fmt.Errorf("%w, management address on uplink", ErrIdentity)
	}
	if m.tunnel == nil {
		return nil
	}
	t := &m.tunnel.Tunnel
	err = networking.CheckLink(t, t.Hub, m.tunnel.listenPort, ifaces, addresses)
	if errors.Is(err, networking.ErrLinkPending) {
		return fmt.Errorf("%w, WireGuard interface", ErrPending)
	}
	link := ifaces["wg0"]
	if err != nil || networking.CheckPeers(t, t.Hub, link.Wireguard.Peers) != nil {
		return fmt.Errorf("%w, WireGuard hub or peer identity", ErrIdentity)
	}
	if t.Operator != nil {
		status, err := list[networking.RouteStatus](s, routes)
		if err != nil {
			return err
		}
		if !networking.RoutesMatch(t, t.Hub, link.Index, status) {
			return fmt.Errorf("%w, WireGuard operator route", ErrIdentity)
		}
	}
	return nil
}
