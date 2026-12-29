// Package wireguard opens a NetworkMember's private network inside the caller.
package wireguard

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"

	"github.com/theking90000/chomage/packages/network/topology"
)

// Network shares one userspace WireGuard device across the member's connections.
type Network struct {
	device *device.Device
	stack  *netstack.Net
	routes map[netip.Addr]bool
}

// Open takes a view from network.Current and the member's wg genkey output.
// The caller owns the returned network.
func Open(view topology.View, text []byte) (*Network, error) {
	return open(view, text, nil)
}

func open(view topology.View, text []byte, tunnel *tunnelBind) (*Network, error) {
	privateKey, publicKey, err := topology.ParsePrivateKey(text)
	defer clear(privateKey)
	if err != nil || publicKey != view.PublicKey {
		return nil, errors.New("WireGuard private key does not match the member")
	}
	local, err := netip.ParseAddr(view.Address)
	if err != nil || !local.Is4() || !view.Subnet.Contains(local) || view.Topology.Address != local.String()+"/32" {
		return nil, errors.New("invalid WireGuard member address")
	}
	var config strings.Builder
	routes := make(map[netip.Addr]bool)
	if view.Endpoint != "" {
		ep, err := netip.ParseAddrPort(view.Endpoint)
		if err != nil || ep.Port() == 0 {
			return nil, errors.New("invalid WireGuard member endpoint")
		}
		fmt.Fprintf(&config, "listen_port=%d\n", ep.Port())
	}
	for _, peer := range view.Topology.Peers {
		public, err := base64.StdEncoding.Strict().DecodeString(peer.PublicKey)
		if err != nil || len(public) != device.NoisePublicKeySize || peer.PublicKey == view.PublicKey {
			return nil, errors.New("invalid WireGuard peer key")
		}
		fmt.Fprintf(&config, "public_key=%x\n", public)
		if peer.Endpoint != "" {
			ep, err := netip.ParseAddrPort(peer.Endpoint)
			if err != nil || !ep.Addr().Is4() || ep.Port() == 0 || (tunnel == nil && view.Subnet.Contains(ep.Addr())) {
				return nil, errors.New("invalid WireGuard peer endpoint")
			}
			fmt.Fprintf(&config, "endpoint=%s\n", ep)
		}
		for _, raw := range peer.AllowedIPs {
			p, err := netip.ParsePrefix(raw)
			if err != nil || p.Bits() != 32 || !view.Subnet.Contains(p.Addr()) || p.Addr() == local || routes[p.Addr()] {
				return nil, errors.New("invalid or duplicate WireGuard route")
			}
			routes[p.Addr()] = true
			fmt.Fprintf(&config, "allowed_ip=%s\n", p)
		}
	}

	bind, mtu := conn.NewDefaultBind(), device.DefaultMTU
	if tunnel != nil {
		bind, mtu = tunnel, TunnelMTU
	}
	tun, stack, err := netstack.CreateNetTUN([]netip.Addr{local}, nil, mtu)
	if err != nil {
		return nil, err
	}
	dev := device.NewDevice(tun, bind, device.NewLogger(device.LogLevelSilent, ""))
	if err = dev.SetPrivateKey(device.NoisePrivateKey(privateKey)); err == nil {
		err = dev.IpcSet(config.String())
	}
	if err == nil {
		err = dev.Up()
	}
	if err != nil {
		dev.Close()
		return nil, err
	}
	return &Network{device: dev, stack: stack, routes: routes}, nil
}

// DialTCP connects to a service on a routed member address.
func (n *Network) DialTCP(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
	return n.dial(ctx, "tcp4", dst)
}

// DialUDP opens a connected UDP socket. Reachability remains unverified.
func (n *Network) DialUDP(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
	return n.dial(ctx, "udp4", dst)
}

func (n *Network) dial(ctx context.Context, protocol string, dst netip.AddrPort) (net.Conn, error) {
	select {
	case <-n.device.Wait():
		return nil, net.ErrClosed
	default:
	}
	if dst.Port() == 0 || !n.routes[dst.Addr()] {
		return nil, errors.New("destination outside WireGuard peer routes or missing port")
	}
	return n.stack.DialContext(ctx, protocol, dst.String())
}

// Close releases the device and its UDP sockets after callers close their connections.
func (n *Network) Close() {
	// Drain peer delivery before the userspace TUN closes its packet channel.
	_ = n.device.Down()
	n.device.Close()
}
