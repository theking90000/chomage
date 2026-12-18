package commission

import (
	"errors"
	"fmt"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/networking"
)

func (s *session) network() error {
	m := s.m
	ifaces, err := list[networking.LinkStatus](s, links)
	if err != nil {
		return err
	}
	matches := 0
	for name, l := range ifaces {
		if strings.ToLower(l.HardwareAddr) == m.Identity.MAC {
			if name != m.Provisioning.Link || l.OperationalState != "up" {
				return fmt.Errorf("%w, uplink", ErrIdentity)
			}
			matches++
		}
	}
	if matches != 1 {
		return fmt.Errorf("%w, MAC", ErrIdentity)
	}
	addresses, err := list[networking.AddressStatus](s, addrs)
	if err != nil {
		return err
	}
	matches = 0
	for id, a := range addresses {
		if !a.Address.IsValid() || a.LinkName == "" {
			return ErrEvidence
		}
		if a.Address.Addr().String() == m.Address {
			if a.LinkName != m.Provisioning.Link || id != a.LinkName+"/"+a.Address.String() {
				return ErrIdentity
			}
			matches++
		}
	}
	if matches != 1 {
		return fmt.Errorf("%w, API address on uplink", ErrIdentity)
	}
	if m.tunnel == nil {
		return nil
	}
	peer := intent.TunnelPeer{PublicKey: m.tunnel.publicKey, Address: m.nodeIP}
	err = networking.CheckLink(peer, m.tunnel.listenPort, ifaces, addresses)
	if errors.Is(err, networking.ErrLinkPending) {
		return fmt.Errorf("%w, WireGuard interface", ErrPending)
	}
	if err != nil || len(ifaces["wg0"].Wireguard.Peers) != 0 {
		return fmt.Errorf("%w, expected the enrolled WireGuard hub with no peers", ErrIdentity)
	}
	return nil
}
