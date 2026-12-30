package main

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	listener "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	xds "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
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

// A Gateway conflict leaves ports uncertain. Update only the source policy
// of an existing managed rule, without creating or adopting a rule.
func (p *pass) syncFirewallSources(name string) error {
	api := p.api(firewallRules)
	rule, err := api.Get(p, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if rule.GetDeletionTimestamp() != nil || rule.GetLabels()[owner] != "true" || !meta.IsControlledBy(rule, p.class) {
		return nil
	}
	sources, _, err := u.NestedSlice(rule.Object, "spec", "sources")
	if err != nil || slices.Equal(sources, p.firewallSources) {
		return err
	}
	if err := u.SetNestedSlice(rule.Object, p.firewallSources, "spec", "sources"); err != nil {
		return err
	}
	_, err = api.Update(p, rule, meta.UpdateOptions{})
	if err == nil {
		p.changed = true
	}
	return err
}

// Use the published snapshot so shared Edges, redirects and pending TLS
// certificates all follow the same listener decisions as Envoy.
func (p *pass) firewall(nodes map[string]machine) error {
	var failures error
	// Only machines affected by Gateway conflicts have been marked so far.
	for name := range p.wanted[firewallRules] {
		failures = errors.Join(failures, p.syncFirewallSources(name))
	}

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
