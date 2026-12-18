package installation

import (
	"errors"
	"fmt"
	"net/netip"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
	"github.com/theking90000/chomage/infrastructure/networking"
)

var errOverlap = errors.New("observed uplink or route conflicts with the Tunnel, pod or service networks, verify the DHCP configuration and assigned ranges")

// TunnelPlan describes public network roles only. Call it for human review,
// never in the redacted machine-readable report.
func TunnelPlan(c intent.Config) string {
	t := c.Tunnel
	if t == nil {
		return ""
	}
	name := c.InstallTarget()
	node := c.NodeAddress(name)
	if node == "" {
		var err error
		node, err = t.NextAddress()
		if err != nil {
			return ""
		}
	}
	if name != t.Hub {
		source := t.Peers[name].Source
		if source == "" {
			source = "confirm at enrollment"
		}
		return fmt.Sprintf("Tunnel %s · hub %s · UDP endpoint %s\nWorker %s · management %s · private node %s · public egress %s", t.Name, t.Hub, t.Endpoint, name, c.Machines[name].Address, node, source)
	}
	if t.Operator != nil || c.Cluster.Trust == (intent.Trust{}) {
		operator, err := t.OperatorAddress()
		if err != nil {
			return ""
		}
		return fmt.Sprintf("Tunnel %s · hub %s · UDP endpoint %s\nManagement %s · Kubernetes and etcd %s · WireGuard subnet %s\nAfter installation only WireGuard UDP accepts public IPv4 traffic for administration. Bootstrap uses %s/32 for private Talos and Kubernetes access. The encrypted Key resources include a separate operator identity.",
			t.Name, t.Hub, t.Endpoint, c.Machines[t.Hub].Address, node, t.Subnet, operator)
	}
	return fmt.Sprintf("Tunnel %s · hub %s · UDP endpoint %s\nManagement %s · Kubernetes and etcd %s · WireGuard subnet %s\nThe first hub has no remote peers or UDP ingress. Bootstrap keeps its private key in the encrypted Key resources.",
		t.Name, t.Hub, t.Endpoint, c.Machines[t.Hub].Address, node, t.Subnet)
}

func verifyUplink(c intent.Config, address string, bits int, gateway string, routes []debian.Route) error {
	if c.Tunnel == nil {
		return nil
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

func verifyDebianUplink(c intent.Config, link debian.Link) error {
	if c.Tunnel != nil && link.MTU < networking.MinimumIPv4MTU {
		return fmt.Errorf("Tunnel requires a management link MTU of at least %d, observed %d", networking.MinimumIPv4MTU, link.MTU)
	}
	return verifyUplink(c, link.Address, link.PrefixLength, link.Gateway, link.Routes)
}
