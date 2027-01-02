package talosenrollment

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net/netip"

	"go.yaml.in/yaml/v4"

	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment/internal/linuxhost"
)

// Linux platform manifests from Image Factory's v1.15.0 metal installer.
const installer = "factory.talos.dev/metal-installer/376567988ad370138ad8b2698212367b8edcb69b5fd68c80be1f2ec7d603b4ba@sha256:"

var images = map[string]string{
	"amd64": installer + "4fbdead750db25ec5ad215570b0eb5639668db16a10fe833663261b455997012",
	"arm64": installer + "c6322961b1335d266d80ad641f70410f887aca42d82704a1a9fa71aeefaf4a93",
}

type object = map[string]any
type documents []object

func parse(data []byte) (documents, error) {
	var docs documents
	if len(data) == 0 || len(data) > 1<<20 || yaml.Load(data, &docs, yaml.WithAllDocuments()) != nil {
		return nil, blocked("invalid native Talos documents")
	}
	return docs, nil
}

func (docs documents) find(kind, name string) object {
	for _, d := range docs {
		k, _ := d["kind"].(string)
		n, _ := d["name"].(string)
		if k == kind && n == name {
			return d
		}
	}
	return nil
}

func child(d object, field string) object { v, _ := d[field].(object); return v }
func text(d object, field string) string  { v, _ := d[field].(string); return v }
func list(d object, field string) []any   { v, _ := d[field].([]any); return v }

func (docs documents) build() ([]byte, error) {
	raw, err := yaml.Dump(docs, yaml.WithAllDocuments())
	defer clear(raw)
	if err != nil {
		return nil, blocked("cannot encode Talos documents")
	}
	data, err := talos.Build(raw)
	if err != nil {
		return nil, blocked("build Talos configuration: %v", err)
	}
	return data, nil
}

func sameCA(data []byte, roots *x509.CertPool) bool {
	docs, err := parse(data)
	if err != nil {
		return false
	}
	ca := child(child(docs.find("", ""), "machine"), "ca")
	cert, err := base64.StdEncoding.DecodeString(text(ca, "crt"))
	expected := x509.NewCertPool()
	return err == nil && expected.AppendCertsFromPEM(cert) && expected.Equal(roots)
}

func doc(kind string, fields object) object {
	fields["apiVersion"] = "v1alpha1"
	fields["kind"] = kind
	return fields
}

func diskConfig(arch, path string) object {
	return doc("UnattendedInstallConfig", object{
		"installer":    object{"image": images[arch]},
		"provisioning": object{"diskSelector": object{"match": fmt.Sprintf("disk.dev_path == %q", path)}, "wipe": false},
	})
}

func alias(mac string) object {
	match := fmt.Sprintf("mac(size(link.permanent_addr) == 0 ? link.hardware_addr : link.permanent_addr) == %q", mac)
	return doc("LinkAliasConfig", object{"name": "uplink0", "selector": object{"match": match}})
}

// Preserve the verified guest uplink even if the SSH endpoint is forwarded or
// the kernel renames the interface on the first Talos boot.
func uplink(link linuxhost.Link) documents {
	physical := doc("LinkConfig", object{"name": "uplink0", "up": true})
	docs := documents{alias(link.MAC), physical}
	if !link.StaticIPv4 {
		return append(docs, doc("DHCPv4Config", object{"name": "uplink0", "clientIdentifier": "mac"}))
	}
	prefix := netip.PrefixFrom(netip.MustParseAddr(link.Address), link.PrefixLength)
	physical["addresses"] = []object{{"address": prefix.String()}}
	var routes []object
	if !prefix.Contains(netip.MustParseAddr(link.Gateway)) {
		routes = append(routes, object{"destination": link.Gateway + "/32"})
	}
	physical["routes"] = append(routes, object{"gateway": link.Gateway})
	var servers []object
	for _, ip := range link.Resolvers {
		servers = append(servers, object{"address": ip.String()})
	}
	return append(docs, doc("ResolverConfig", object{"nameservers": servers}))
}

func rule(name, protocol string, allowed []any, ports ...int) object {
	// Match the untyped lists returned by parse for a direct comparison.
	numbers := make([]any, len(ports))
	for i, port := range ports {
		numbers[i] = port
	}
	return doc("NetworkRuleConfig", object{"name": name, "portSelector": object{
		"protocol": protocol, "ports": numbers,
	}, "ingress": allowed})
}

const mtu = 1420

// The member's published view already includes the routes through relays.
// accessFrom chooses a client and never participates in rendering this view.
func wireguardDocs(node network.View, key, maintenanceSource string) (documents, error) {
	var peers, routes []object
	var sources []any
	for _, p := range node.Topology.Peers {
		peer := object{"publicKey": p.PublicKey, "allowedIPs": p.AllowedIPs}
		if p.Endpoint != "" {
			peer["endpoint"] = p.Endpoint
			peer["persistentKeepaliveInterval"] = "25s"
		}
		peers = append(peers, peer)
		for _, ip := range p.AllowedIPs {
			routes = append(routes, object{"source": node.Address, "destination": ip})
			sources = append(sources, object{"subnet": ip})
		}
	}
	if len(sources) == 0 {
		return nil, blocked("no WireGuard management route")
	}
	wg := doc("WireguardConfig", object{"name": "wg0", "up": true, "mtu": mtu, "privateKey": key,
		"addresses": []object{{"address": node.Topology.Address}}, "peers": peers, "routes": routes})
	if maintenanceSource != "" {
		sources = []any{object{"subnet": maintenanceSource}}
	}
	docs := documents{wg, doc("NetworkDefaultActionConfig", object{"ingress": "block"}), rule("chomage-talos", "tcp", sources, apiPort)}
	if node.Endpoint != "" {
		ep, err := netip.ParseAddrPort(node.Endpoint)
		if err != nil || ep.Port() == 0 {
			return nil, blocked("invalid WireGuard endpoint")
		}
		wg["listenPort"] = int(ep.Port())
		docs = append(docs, rule("chomage-wireguard", "udp", []any{object{"subnet": "0.0.0.0/0"}}, int(ep.Port())))
	}
	return docs, nil
}

func (t *target) installConfig(ctx context.Context, f linuxhost.Facts) ([]byte, error) {
	docs, err := parse(t.config)
	if err != nil {
		return nil, err
	}
	machine := child(docs.find("", ""), "machine")
	if machine == nil || len(list(machine, "certSANs")) != 0 || images[f.Arch] == "" {
		return nil, blocked("unsupported base configuration or platform")
	}
	machine["certSANs"] = []string{t.node.Address}
	key, err := privateKey(ctx, t.node)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	wg, err := wireguardDocs(t.node, string(bytes.TrimSpace(key)), "")
	if err != nil {
		return nil, err
	}
	docs = append(docs, diskConfig(f.Arch, f.Identity.Disk), doc("HostnameConfig", object{"hostname": t.Machine}))
	docs = append(docs, uplink(f.Link)...)
	docs = append(docs, wg...)
	return append(docs, t.ingress.rules(docs, t.node)...).build()
}
