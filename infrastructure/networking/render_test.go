package networking

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"maps"
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"
)

func inspectPatch(t *testing.T, m Mesh, name string, keys map[string][]byte) (map[string]document, map[string]string) {
	t.Helper()
	b, err := m.Render(name, keys[name])
	if err != nil {
		t.Fatal(err)
	}
	defer clear(b)
	for node, key := range keys {
		if bytes.Contains(b, []byte(base64.StdEncoding.EncodeToString(key))) != (node == name) {
			t.Fatal("patch included the wrong private material")
		}
	}
	docs := map[string]document{}
	rules := map[string]string{}
	decoder := yaml.NewDecoder(bytes.NewReader(b))
	for {
		var n yaml.Node
		if err := decoder.Decode(&n); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal("invalid YAML")
		}
		var doc document
		if n.Decode(&doc) != nil || doc.APIVersion != "v1alpha1" {
			t.Fatal("invalid document")
		}
		id := doc.Kind
		if id == "NetworkRuleConfig" {
			id += "/" + doc.Name
			var rule struct{ Ingress []subnet }
			if n.Decode(&rule) != nil || len(rule.Ingress) == 0 || doc.Selector == nil || len(doc.Selector.Ports) == 0 {
				t.Fatal("invalid firewall rule")
			}
			for _, port := range doc.Selector.Ports {
				key := fmt.Sprintf("%s/%d", doc.Selector.Protocol, port)
				if _, ok := rules[key]; ok {
					t.Fatal("overlapping port selectors")
				}
				var sources []string
				for _, source := range rule.Ingress {
					sources = append(sources, source.Subnet)
				}
				rules[key] = fmt.Sprint(sources)
			}
		}
		if _, ok := docs[id]; ok {
			t.Fatal("duplicate document")
		}
		docs[id] = doc
	}
	if docs["NetworkDefaultActionConfig"].Ingress != "block" {
		t.Fatal("expected blocked host ingress by default")
	}
	return docs, rules
}

func TestHubFirewallAndRoutes(t *testing.T) {
	m, keys := example(t)
	other := m.Nodes["metal"]
	other.ControlPlane = true
	m.Nodes["metal"] = other
	docs, rules := inspectPatch(t, m, "hub", keys)
	expected := map[string]string{
		"udp/51820": "[198.51.100.40/32 203.0.113.17/32]",
		"udp/4789":  "[10.68.0.2/32 10.68.0.3/32]",
		"tcp/10250": "[10.68.0.3/32]",
		"tcp/50000": "[10.68.0.3/32 203.0.113.8/32]",
		"tcp/50001": "[10.68.0.2/32 10.68.0.3/32]",
		"tcp/2379":  "[10.68.0.3/32]", "tcp/2380": "[10.68.0.3/32]",
		"tcp/6443": "[10.244.0.0/16 10.55.0.0/28 10.68.0.2/32 10.68.0.3/32]",
	}
	if !maps.Equal(expected, rules) {
		t.Fatal("incorrect control-plane source or port policy")
	}
	link := docs["LinkConfig"]
	if !link.Up || link.Name != "ens3" || !slices.Equal(link.Addresses, []address{{"192.0.2.10/32"}, {"2001:db8:18::10/128"}}) ||
		!slices.Equal(link.Routes, []route{{Destination: "192.0.2.254/32"}, {Gateway: "192.0.2.254"}, {Destination: "fe80::1/128"}, {Gateway: "fe80::1"}}) {
		t.Fatal("off-prefix gateway must have a direct link route before the corresponding default")
	}
	if _, ok := docs["DHCPv4Config"]; ok {
		t.Fatal("unexpected DHCP on static link")
	}
	if !slices.Equal(docs["ResolverConfig"].Nameservers, []address{{"192.0.2.53"}, {"2001:db8:18::53"}}) {
		t.Fatal("resolver priority changed")
	}
	wg := docs["WireguardConfig"]
	if wg.Name != "wg0" || !wg.Up || wg.MTU != 1420 || wg.ListenPort != 51820 ||
		!slices.Equal(wg.Addresses, []address{{"10.68.0.1/32"}}) || len(wg.Peers) != 2 || len(wg.Routes) != 2 {
		t.Fatal("invalid WireGuard hub")
	}
	for i, other := range []string{"metal", "nat"} {
		p := wg.Peers[i]
		ip := m.Nodes[other].Tunnel.String() + "/32"
		if p.PublicKey != m.Nodes[other].PublicKey || p.Keepalive != "" || p.Endpoint != "" || !slices.Equal(p.AllowedIPs, []string{ip}) ||
			wg.Routes[i] != (route{Destination: ip, Source: "10.68.0.1"}) {
			t.Fatal("hub must bind each spoke key and route to one source address")
		}
	}
}

func TestNATSpokeAndOnLinkGateway(t *testing.T) {
	m, keys := example(t)
	m.OverlayPort = 8472
	m.MTU = 1360
	docs, rules := inspectPatch(t, m, "nat", keys)
	expected := map[string]string{
		"udp/51820": "[192.0.2.10/32]", "udp/8472": "[10.68.0.1/32 10.68.0.3/32]",
		"tcp/50000": "[10.68.0.1/32]", "tcp/10250": "[10.68.0.1/32]",
	}
	if !maps.Equal(expected, rules) {
		t.Fatal("worker opened unexpected ports or sources")
	}
	if docs["DHCPv4Config"].Name != "eth0" || docs["DHCPv4Config"].ClientID != "mac" || len(docs["LinkConfig"].Addresses) != 0 || len(docs["LinkConfig"].Routes) != 0 {
		t.Fatal("invalid DHCP uplink")
	}
	wg := docs["WireguardConfig"]
	if len(wg.Peers) != 1 || wg.MTU != 1360 || len(wg.Routes) != 2 {
		t.Fatal("expected one route per remote identity through one peer")
	}
	p := wg.Peers[0]
	if p.PublicKey != m.Nodes["hub"].PublicKey || p.Endpoint != "192.0.2.10:51820" || p.Keepalive != "25s" ||
		!slices.Equal(p.AllowedIPs, []string{"10.68.0.1/32", "10.68.0.3/32"}) {
		t.Fatal("spoke needs a fixed hub and tightly scoped allowed IPs")
	}
	for i, ip := range p.AllowedIPs {
		if wg.Routes[i] != (route{Destination: ip, Source: "10.68.0.2"}) {
			t.Fatal("spoke route and allowed IP differ")
		}
	}
	docs, _ = inspectPatch(t, m, "metal", keys)
	link := docs["LinkConfig"]
	if !slices.Equal(link.Addresses, []address{{"192.168.10.17/24"}}) || !slices.Equal(link.Routes, []route{{Gateway: "192.168.10.1"}}) {
		t.Fatal("on-link gateway should only need the gateway default")
	}
}
