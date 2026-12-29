package talosenrollment

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"time"

	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/network/wireguard"
)

// The outer pair can send only between two spare addresses via the selected
// relay. The inner peer still authenticates the installer end to end.
type relayTransport struct {
	network.RelayPair
	guestKey []byte
	key      []byte
	until    time.Time
}

const maintenancePort = 51821

func (n *bootNetwork) viaRelay(relay network.View, inner documents) (documents, error) {
	host, hostPub, err := temporaryKey()
	if err != nil {
		return nil, err
	}

	local, localPub, err := temporaryKey()
	if err != nil {
		clear(host)
		return nil, err
	}
	pair, err := network.NewRelayPair(relay, localPub, hostPub)
	if err != nil {
		clear(local)
		clear(host)
		return nil, blocked("temporary relay addresses: %v", err)
	}
	n.relay = &relayTransport{RelayPair: pair, key: local, guestKey: host}
	// The outer endpoint is inside the permanent subnet, but outside the
	// point-to-point tunnel. Only the two inner /32s are routed on wg0.
	n.from.Topology.Peers[0].Endpoint = net.JoinHostPort(pair.To.Address, strconv.Itoa(maintenancePort))
	wg := inner.find("WireguardConfig", "wg0")
	wg["listenPort"] = maintenancePort
	wg["mtu"] = wireguard.TunnelMTU
	outer, err := wireguardDocs(pair.To, string(host), "")
	if err != nil {
		return nil, err
	}
	link := outer.find("WireguardConfig", "wg0")
	link["name"] = "wg1"
	ingress := rule("chomage-maintenance", "udp", []any{object{"subnet": pair.From.Topology.Address}}, maintenancePort)
	return append(inner, link, ingress), nil
}

func (n *bootNetwork) dial(ctx context.Context, dst netip.AddrPort) (net.Conn, func(), error) {
	var device, outer *wireguard.Network
	var err error
	if n.relay != nil {
		outer, err = wireguard.Open(n.relay.From, n.relay.key)
		if err != nil {
			return nil, nil, blocked("cannot open temporary relay transport")
		}
		device, err = outer.Tunnel(ctx, n.from, n.key)
	} else {
		device, err = wireguard.Open(n.from, n.key)
	}
	closeDevices := func() {
		if device != nil {
			device.Close()
		}
		if outer != nil {
			outer.Close()
		}
	}
	if err != nil {
		closeDevices()
		return nil, nil, blocked("cannot open temporary WireGuard network")
	}
	dial, stop := context.WithTimeout(ctx, 90*time.Second)
	defer stop()
	c, err := device.DialTCP(dial, dst)
	if err != nil {
		closeDevices()
		if n.relay != nil {
			return nil, nil, unknown("waiting for GRUB maintenance through the temporary relay routes")
		}
		return nil, nil, unknown("cannot reach the temporary peer, check the GRUB boot and forwarded UDP endpoint")
	}
	return c, closeDevices, nil
}
