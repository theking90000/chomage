package main

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	listener "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	xds "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
)

// An empty source list opts out of host-wide firewall access.
func parseFirewallSources(value string) ([]any, error) {
	var sources []any
	if strings.Count(value, ",") >= 256 {
		return nil, fmt.Errorf("firewallSources allows at most 256 prefixes")
	}
	if value == "" {
		return nil, nil
	}
	for _, raw := range strings.Split(value, ",") {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil || !prefix.Addr().Is4() || prefix != prefix.Masked() || slices.Contains(sources, any(raw)) {
			return nil, fmt.Errorf("expected distinct IPv4 network prefixes in firewallSources, got %q", raw)
		}
		sources = append(sources, raw)
	}
	return sources, nil
}

func firewallName(node string) string {
	name := "ingress-" + node
	if len(name) > 253 {
		return hostnameID(node)
	}
	return name
}

// Use the published snapshot so shared Edges, redirects and pending TLS
// certificates all follow the same listener decisions as Envoy.
func (p *pass) firewall(nodes map[string]machine) error {
	var failures error

	for node, m := range nodes {
		name := firewallName(node)
		if len(m) == 0 || p.wanted[firewallRules][name] {
			continue
		}
		snapshot, err := p.cache.GetSnapshot(node)
		if err != nil {
			return err
		}
		open := map[uint32]bool{}
		for _, res := range snapshot.GetResources(xds.ListenerType) {
			socket := res.(*listener.Listener).GetAddress().GetSocketAddress()
			ip, err := netip.ParseAddr(socket.GetAddress())
			if err != nil {
				return err
			}
			if ip.Is4() {
				open[socket.GetPortValue()] = true
			}
		}
		var ports []any
		for _, port := range []uint32{80, 443} {
			if open[port] {
				ports = append(ports, int64(port))
			}
		}
		if len(ports) == 0 {
			continue
		}
		_, err = p.ensure(firewallRules, "FirewallRule", name, object{
			"machine": node, "protocol": "tcp", "ports": ports, "sources": p.firewallSources,
		})
		if err != nil {
			// ensure records the name before writing. A conflict on one
			// machine must not leave a withdrawn port open on another.
			failures = errors.Join(failures, err)
		}
	}
	return errors.Join(failures, p.prune(firewallRules))
}
