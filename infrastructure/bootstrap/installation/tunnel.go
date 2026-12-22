package installation

import (
	"errors"
	"fmt"
	"net/netip"

	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
	"github.com/theking90000/chomage/infrastructure/networking"
)

var errOverlap = errors.New("observed uplink or route conflicts with the WireGuard, pod or service networks, verify the DHCP configuration and assigned ranges")

func verifyUplink(c instance.Config, address string, bits int, gateway string, routes []debian.Route) error {
	if c.Tunnel == nil {
		return errors.New("missing management Network")
	}
	ip, err := netip.ParseAddr(address)
	gw, e := netip.ParseAddr(gateway)
	if err != nil || e != nil || !ip.Is4() || !gw.Is4() || bits < 1 || bits > 32 ||
		ip.String() != c.Machines[c.InstallTarget()].Address ||
		c.Tunnel.Overlaps(netip.PrefixFrom(ip, bits)) || c.Tunnel.Overlaps(netip.PrefixFrom(gw, 32)) {
		return errOverlap
	}
	for _, r := range routes {
		dest, e := netip.ParsePrefix(r.Destination)
		if e != nil || dest != dest.Masked() || dest.Bits() > 0 && c.Tunnel.Overlaps(dest) {
			return errOverlap
		}
		for _, raw := range []string{r.Gateway, r.Source} {
			if raw == "" {
				continue
			}
			next, e := netip.ParseAddr(raw)
			if e != nil || c.Tunnel.Overlaps(netip.PrefixFrom(next, next.BitLen())) {
				return errOverlap
			}
		}
	}
	return nil
}

func verifyDebianUplink(c instance.Config, link debian.Link) error {
	if link.MTU < networking.MinimumIPv4MTU {
		return fmt.Errorf("WireGuard requires a management link MTU of at least %d, observed %d", networking.MinimumIPv4MTU, link.MTU)
	}
	return verifyUplink(c, link.Address, link.PrefixLength, link.Gateway, link.Routes)
}
