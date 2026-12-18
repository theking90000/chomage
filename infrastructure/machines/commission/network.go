package commission

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
)

type linkStatus struct {
	HardwareAddr, OperationalState string
	Kind, Type, Flags              string
	Index, MTU                     uint32
	LinkState                      *bool
	Wireguard                      *struct {
		PublicKey    string
		ListenPort   uint16
		FirewallMark *uint32
		Peers        []json.RawMessage
		PrivateKey   json.RawMessage
	}
}

type addressStatus struct {
	Address                        netip.Prefix
	Local                          netip.Addr
	LinkName, Family, Scope, Flags string
	LinkIndex                      uint32
}

func (s *session) network() error {
	m := s.m
	ifaces, err := list[linkStatus](s, links)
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
	addresses, err := list[addressStatus](s, addrs)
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
	if m.tunnel != nil {
		return m.tunnel.verify(m.nodeIP, ifaces, addresses)
	}
	return nil
}

// Talos v1.14.8 accepts up and unknown for a virtual interface. LinkState
// comes from ethtool and can be false when the driver has no carrier report.
// Verify the actual netlink flags, in Talos LinkFlags serialization order.
func (t tunnel) verify(ip string, ifaces map[string]linkStatus, addresses map[string]addressStatus) error {
	link, found := ifaces["wg0"]
	if !found {
		return fmt.Errorf("%w, waiting for wg0", ErrPending)
	}
	if link.Index == 0 || link.Kind != "wireguard" || link.Type != "nohdr" || link.MTU != 1420 ||
		link.LinkState == nil || (link.OperationalState != "up" && link.OperationalState != "unknown") ||
		link.Flags != "UP,POINTTOPOINT,RUNNING,NOARP,LOWER_UP" {
		return fmt.Errorf("%w, WireGuard interface state", ErrIdentity)
	}
	wg := link.Wireguard
	if wg == nil || wg.PublicKey != t.publicKey || wg.ListenPort != t.listenPort ||
		wg.FirewallMark == nil || *wg.FirewallMark != 0 || wg.PrivateKey != nil || wg.Peers == nil || len(wg.Peers) != 0 {
		return fmt.Errorf("%w, WireGuard listener or peers", ErrIdentity)
	}
	for name, other := range ifaces {
		if name != "wg0" && (other.Index == link.Index || other.Wireguard != nil && other.Wireguard.PublicKey == t.publicKey) {
			return fmt.Errorf("%w, ambiguous WireGuard interface", ErrIdentity)
		}
	}
	// Match the exact local /32 on this kernel interface. Reject a second
	// address on the link or the same identity appearing on another link.
	want, err := netip.ParsePrefix(ip + "/32")
	if err != nil || !want.Addr().Is4() {
		return ErrRequest
	}
	found = false
	for id, a := range addresses {
		if a.LinkName != "wg0" && a.LinkIndex != link.Index && !strings.HasPrefix(id, "wg0/") &&
			a.Address.Addr().Unmap() != want.Addr() && a.Local.Unmap() != want.Addr() {
			continue
		}
		if id != "wg0/"+want.String() || a.Address != want || a.Local != want.Addr() || a.LinkName != "wg0" ||
			a.LinkIndex != link.Index || a.Family != "inet4" || a.Scope != "global" || a.Flags != "permanent" {
			return fmt.Errorf("%w, WireGuard node address", ErrIdentity)
		}
		found = true
	}
	if !found {
		return fmt.Errorf("%w, waiting for the WireGuard node address", ErrPending)
	}
	return nil
}
