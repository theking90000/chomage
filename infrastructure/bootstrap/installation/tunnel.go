package installation

import (
	"errors"
	"fmt"
	"net/netip"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/debian"
)

var errOverlap = errors.New("Tunnel subnet conflicts with the observed uplink or gateway, choose a disjoint private subnet before enrollment")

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
	return fmt.Sprintf("Tunnel %s · hub %s · UDP endpoint %s\nManagement %s · Kubernetes and etcd %s · WireGuard subnet %s\nThe first hub has no remote peers or UDP ingress. Bootstrap keeps its private key in the encrypted Keyring.",
		t.Name, t.Hub, t.Endpoint, c.Machines[t.Hub].Address, node, t.Subnet)
}

func verifyUplink(c intent.Config, address string, bits int, gateway string, routes []debian.Route) error {
	if c.Tunnel == nil {
		return nil
	}
	p, err := netip.ParsePrefix(c.Tunnel.Subnet)
	ip, e1 := netip.ParseAddr(address)
	gw, e2 := netip.ParseAddr(gateway)
	if err != nil || e1 != nil || e2 != nil || !ip.Is4() || !gw.Is4() || bits < 1 || bits > 32 ||
		ip.String() != c.Machines[c.InstallTarget()].Address || p.Overlaps(netip.PrefixFrom(ip, bits)) || p.Contains(gw) {
		return errOverlap
	}
	for _, r := range routes {
		dest, e := netip.ParsePrefix(r.Destination)
		if e != nil || dest.Bits() > 0 && p.Overlaps(dest) {
			return errOverlap
		}
		if r.Gateway != "" {
			next, e := netip.ParseAddr(r.Gateway)
			if e != nil || p.Contains(next) {
				return errOverlap
			}
		}
	}
	return nil
}

func verifyDebianUplink(c intent.Config, link debian.Link) error {
	return verifyUplink(c, link.Address, link.PrefixLength, link.Gateway, link.Routes)
}
