package main

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	listener "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	xds "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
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

// Before discovery, only narrow access. Any new source must wait for
// firewall to confirm the machine and ports from the published snapshot.
func sourcesCovered(current, desired []any) bool {
	for _, raw := range desired {
		want, err := netip.ParsePrefix(raw.(string))
		if err != nil || !slices.ContainsFunc(current, func(value any) bool {
			text, _ := value.(string)
			have, err := netip.ParsePrefix(text)
			return err == nil && have.Bits() <= want.Bits() && have.Contains(want.Addr())
		}) {
			return false
		}
	}
	return true
}

// Revocation can withdraw listeners before Edge discovery. Restrict owned
// rules from that snapshot even when the rest of the pass cannot run.
func (p *pass) narrowFirewall() error {
	api := p.api(firewallRules)
	list, err := api.List(p, meta.ListOptions{LabelSelector: owner + "=true"})
	if err != nil {
		return err
	}
	var failures error
	known := map[string]protocolPorts{}
	for i := range list.Items {
		rule := &list.Items[i]
		if rule.GetDeletionTimestamp() != nil || rule.GetLabels()[owner] != "true" || !meta.IsControlledBy(rule, p.role) {
			continue
		}
		node, _, _ := u.NestedString(rule.Object, "spec", "machine")
		// A fresh controller has no evidence about this node's listeners yet.
		if _, ok := p.previous[node]; ok && known[node] == nil {
			open, err := p.publishedPorts(node)
			if err != nil {
				failures = errors.Join(failures, err)
				continue
			}
			known[node] = open
		}
		keep, err := p.narrowRule(rule, known[node])
		if err == nil && !keep {
			err = p.remove(api, rule)
		}
		failures = errors.Join(failures, err)
	}
	return failures
}

type protocolPorts map[string]map[uint32]bool

// A nil port inventory permits only source restrictions. An empty inventory
// confirms the last listener was removed. Return false to delete the rule.
func (p *pass) narrowRule(item *u.Unstructured, open protocolPorts) (bool, error) {
	changed := false
	if open != nil {
		protocol, _, _ := u.NestedString(item.Object, "spec", "protocol")
		desired := open[protocol]
		ports, _, err := u.NestedSlice(item.Object, "spec", "ports")
		if err != nil {
			return false, err
		}
		keep := slices.DeleteFunc(ports, func(v any) bool {
			port, ok := v.(int64)
			return !ok || !desired[uint32(port)]
		})
		if len(keep) == 0 {
			return false, nil
		}
		if len(keep) != len(ports) {
			if err := u.SetNestedSlice(item.Object, keep, "spec", "ports"); err != nil {
				return false, err
			}
			changed = true
		}
	}
	sources, _, err := u.NestedSlice(item.Object, "spec", "sources")
	if err != nil {
		return false, err
	}
	if !slices.Equal(sources, p.firewallSources) && sourcesCovered(sources, p.firewallSources) {
		if err := u.SetNestedSlice(item.Object, p.firewallSources, "spec", "sources"); err != nil {
			return false, err
		}
		changed = true
	}
	if changed {
		if _, err := p.api(firewallRules).Update(p, item, meta.UpdateOptions{}); err != nil {
			return false, err
		}
		p.changed = true
	}
	return true, nil
}

func (p *pass) publishedPorts(node string) (protocolPorts, error) {
	snapshot, err := p.cache.GetSnapshot(node)
	if err != nil {
		return nil, err
	}
	open := protocolPorts{"tcp": {}, "udp": {}}
	for _, res := range snapshot.GetResources(xds.ListenerType) {
		socket := res.(*listener.Listener).GetAddress().GetSocketAddress()
		ip, err := netip.ParseAddr(socket.GetAddress())
		if err != nil {
			return nil, err
		}
		if ip.Is4() {
			open[strings.ToLower(socket.GetProtocol().String())][socket.GetPortValue()] = true
		}
	}
	return open, nil
}

// Use the published snapshot so shared Edges, redirects and pending TLS
// certificates all follow the same listener decisions as Envoy.
func (p *pass) firewall(nodes map[string]machine) error {
	var failures error

	p.pendingPorts = map[string]protocolPorts{}
	for node, m := range nodes {
		name := firewallName(node)
		if len(m) == 0 || p.wanted[firewallRules][name] {
			continue
		}
		open, err := p.publishedPorts(node)
		if err != nil {
			return err
		}
		if !p.programmed(node) {
			p.pendingPorts[node] = open
			continue
		}
		for _, protocol := range []string{"tcp", "udp"} {
			for i, chunk := range slices.Collect(slices.Chunk(slices.Sorted(maps.Keys(open[protocol])), 256)) {
				ruleName := name
				if protocol != "tcp" || i > 0 {
					ruleName = hostnameID(fmt.Sprintf("%s/%s/%d", node, protocol, i))
				}
				ports := make([]any, len(chunk))
				for j, port := range chunk {
					ports[j] = int64(port)
				}
				_, err := p.ensure(firewallRules, "FirewallRule", ruleName, object{"machine": node, "protocol": protocol, "ports": ports, "sources": p.firewallSources})
				failures = errors.Join(failures, err)
			}
		}
	}
	return errors.Join(failures, p.prune(firewallRules))
}
