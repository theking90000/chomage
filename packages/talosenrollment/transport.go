package talosenrollment

import (
	"bytes"
	"context"
	"net"
	"net/netip"
	"strconv"
	"time"

	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/network/wireguard"
)

// These addresses exist only inside each isolated maintenance session.
// They never enter the published topology or the relay's routing table.
const (
	maintenanceClient = "169.254.253.1"
	maintenanceGuest  = "169.254.253.2"
	maintenancePort   = 51821
)

var maintenanceSubnet = netip.MustParsePrefix("169.254.253.0/30")

func (t *target) viaRelay(ctx context.Context, n *bootNetwork, relay network.View, inner documents) (documents, error) {
	// Reuse the published return path, restricted to the management member.
	hop, err := network.NextHop(t.node, t.from)
	if err != nil || hop.PublicKey != relay.PublicKey || hop.Endpoint == "" || hop.Endpoint != relay.Endpoint || relay.Revision != t.node.Revision {
		return nil, unknown("waiting for matching WireGuard return route via relay")
	}
	key, err := privateKey(ctx, t.node)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	carrier := t.node
	hop.AllowedIPs = []string{t.from.Topology.Address}
	carrier.Topology.Peers = []network.Peer{hop}
	outer, err := wireguardDocs(carrier, string(bytes.TrimSpace(key)), "")
	if err != nil {
		return nil, err
	}
	// Only the inner interface grants access to the maintenance API.
	n.from.Topology.Peers[0].Endpoint = net.JoinHostPort(t.node.Address, strconv.Itoa(maintenancePort))
	wg := inner.find("WireguardConfig", "wg0")
	wg["name"] = "wg1"
	wg["listenPort"] = maintenancePort
	wg["mtu"] = wireguard.TunnelMTU
	ingress := rule("chomage-maintenance", "udp", []any{object{"subnet": t.from.Topology.Address}}, maintenancePort)
	return append(inner, outer.find("WireguardConfig", "wg0"), ingress), nil
}

func (n *bootNetwork) dial(ctx context.Context, t *target) (net.Conn, func(), error) {
	var device *wireguard.Network
	var err error
	if n.relayed {
		client, e := network.ClientFromContext(ctx, t.accessFrom)
		if e != nil {
			return nil, nil, blocked("access NetworkMember/%s for GRUB maintenance: %v", t.accessFrom, e)
		}
		if client.Revision() != t.from.Revision {
			return nil, nil, unknown("waiting for current management network for GRUB maintenance")
		}
		device, err = client.Tunnel(ctx, n.from, n.key)
	} else {
		device, err = wireguard.Open(n.from, n.key)
	}
	if err != nil {
		return nil, nil, blocked("cannot open temporary WireGuard network")
	}
	dial, stop := context.WithTimeout(ctx, 90*time.Second)
	defer stop()
	c, err := device.DialTCP(dial, netip.AddrPortFrom(netip.MustParseAddr(n.address), apiPort))
	if err != nil {
		device.Close()
		if n.relayed {
			return nil, nil, unknown("waiting for GRUB maintenance through the declared relay")
		}
		return nil, nil, unknown("cannot reach the temporary peer, check the GRUB boot and forwarded UDP endpoint")
	}
	return c, device.Close, nil
}
