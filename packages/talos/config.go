package talos

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/cel"
	"github.com/siderolabs/talos/pkg/machinery/cel/celenv"
	talosconfig "github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/config/container"
	"github.com/siderolabs/talos/pkg/machinery/config/generate"
	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"github.com/siderolabs/talos/pkg/machinery/config/machine"
	"github.com/siderolabs/talos/pkg/machinery/config/types/meta"
	nw "github.com/siderolabs/talos/pkg/machinery/config/types/network"
	"github.com/siderolabs/talos/pkg/machinery/config/validation"
	"github.com/siderolabs/talos/pkg/machinery/constants"
	"github.com/siderolabs/talos/pkg/machinery/nethelpers"
	"go.yaml.in/yaml/v4"

	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/talos/internal/debian"
)

const release = debian.Version

// Platform-specific installer digests from main's matching release catalog.
const image = "factory.talos.dev/metal-installer/376567988ad370138ad8b2698212367b8edcb69b5fd68c80be1f2ec7d603b4ba@sha256:"

var installer = map[string]string{
	"amd64": image + "5509544dd47cae11637fc0f24d4373dddd1c35b586cee8c66edb52ba50ad2788",
	"arm64": image + "1ce8874025e57d7fd2ed4f26e8ad4c0acdbf2f9edcf06103c6b12f357e321a1a",
}

var errConfig = errors.New("invalid Talos installation configuration")

type metal struct{}

func (metal) String() string        { return "metal" }
func (metal) RequiresInstall() bool { return true }
func (metal) InContainer() bool     { return false }

func allow(name string, protocol nethelpers.Protocol, port uint16, source netip.Prefix) *nw.RuleConfigV1Alpha1 {
	r := nw.NewRuleConfigV1Alpha1()
	r.MetaName = name
	r.PortSelector.Protocol = protocol
	r.PortSelector.Ports = nw.PortRanges{{Lo: port, Hi: port}}
	r.Ingress = nw.IngressConfig{{Subnet: source}}
	return r
}

// All paths, including maintenance, have the same default-deny policy.
func (t target) firewall() []config.Document {
	block := nw.NewDefaultActionConfigV1Alpha1()
	block.Ingress = nethelpers.DefaultActionBlock
	return []config.Document{block,
		allow("chomage-wireguard", nethelpers.ProtocolUDP, 51820, netip.MustParsePrefix("0.0.0.0/0")),
		allow("chomage-talos", nethelpers.ProtocolTCP, 50000, netip.MustParsePrefix(t.from.Topology.Address))}
}

func (t target) link(peers []network.Peer) *nw.WireguardConfigV1Alpha1 {
	wg := nw.NewWireguardConfigV1Alpha1("wg0")
	wg.LinkUp = new(true)
	wg.LinkMTU = 1420
	wg.WireguardListenPort = 51820
	wg.LinkAddresses = []nw.AddressConfig{{AddressAddress: netip.MustParsePrefix(t.node.Topology.Address)}}
	for _, p := range peers {
		peer := nw.WireguardPeer{WireguardPublicKey: p.PublicKey}
		if p.Endpoint != "" {
			peer.WireguardEndpoint = meta.AddrPort{AddrPort: netip.MustParseAddrPort(p.Endpoint)}
			peer.WireguardPersistentKeepaliveInterval = 25 * time.Second
		}
		for _, ip := range p.AllowedIPs {
			dst := meta.Prefix{Prefix: netip.MustParsePrefix(ip)}
			peer.WireguardAllowedIPs = append(peer.WireguardAllowedIPs, dst)
			wg.LinkRoutes = append(wg.LinkRoutes, nw.RouteConfig{RouteDestination: dst,
				RouteSource: meta.Addr{Addr: netip.MustParseAddr(t.node.Address)}})
		}
		wg.WireguardPeers = append(wg.WireguardPeers, peer)
	}
	return wg
}

// Select hardware by MAC so a change of kernel interface name is harmless.
func (h host) uplink() ([]config.Document, error) {
	alias := nw.NewLinkAliasConfigV1Alpha1("uplink0")
	expr := fmt.Sprintf("mac(size(link.permanent_addr) == 0 ? link.hardware_addr : link.permanent_addr) == %q", h.mac)
	match, err := cel.ParseBooleanExpression(expr, celenv.LinkLocator())
	if err != nil {
		return nil, errConfig
	}
	alias.Selector.Match = match
	link := nw.NewLinkConfigV1Alpha1("uplink0")
	link.LinkUp = new(true)
	docs := []config.Document{alias, link}
	if h.dhcp {
		dhcp := nw.NewDHCPv4ConfigV1Alpha1("uplink0")
		dhcp.ConfigClientIdentifier = new(nethelpers.ClientIdentifierMAC)
		return append(docs, dhcp), nil
	}
	link.LinkAddresses = []nw.AddressConfig{{AddressAddress: h.address}}
	if !h.address.Contains(h.gateway) {
		link.LinkRoutes = append(link.LinkRoutes, nw.RouteConfig{RouteDestination: meta.Prefix{Prefix: netip.PrefixFrom(h.gateway, 32)}})
	}
	link.LinkRoutes = append(link.LinkRoutes, nw.RouteConfig{RouteGateway: meta.Addr{Addr: h.gateway}})
	return docs, nil
}

// Reuse the same uplink and firewall in the restricted boot and the
// permanent config. Only the latter contains an installation directive.
func (t target) configuration(h host, wg *nw.WireguardConfigV1Alpha1, docs []config.Document) ([]byte, error) {
	uplink, err := h.uplink()
	if err != nil {
		return nil, err
	}
	var resolver *nw.ResolverConfigV1Alpha1
	for i, doc := range docs {
		if r, ok := doc.(*nw.ResolverConfigV1Alpha1); ok {
			resolver = r.DeepCopy()
			docs[i] = resolver
		}
	}
	if len(h.dns) > 0 {
		if resolver == nil {
			resolver = nw.NewResolverConfigV1Alpha1()
			docs = append(docs, resolver)
		}
		for _, ip := range h.dns {
			resolver.ResolverNameservers = append(resolver.ResolverNameservers, nw.NameserverConfig{Address: meta.Addr{Addr: ip}})
		}
	}
	docs = append(docs, uplink...)
	docs = append(docs, wg)
	docs = append(docs, t.firewall()...)
	cfg, err := container.New(docs...)
	if err != nil {
		return nil, errConfig
	}
	if _, err = cfg.ValidateAsClient(metal{}, validation.WithLocal(), validation.WithStrict()); err != nil {
		return nil, errConfig
	}
	raw, err := cfg.Bytes()
	if err != nil || len(raw) > 1<<20 {
		clear(raw)
		return nil, errConfig
	}
	return raw, nil
}

func (t target) installConfig(h host, ca []byte) ([]byte, error) {
	// TODO: not designed. Obtain the selected installation secrets and
	// node key for this target. Verify recovery and the client's CA binding.
	defer clear(nodePrivate)
	defer clear(installationSecrets)
	if !matchesKey(nodePrivate, t.node.PublicKey) || installer[h.arch] == "" {
		return nil, errConfig
	}
	contract := talosconfig.TalosVersion1_14.DisableKubernetes().DisableEtcd()
	bundle := &secrets.Bundle{Clock: secrets.NewClock()}
	if yaml.Unmarshal(installationSecrets, bundle) != nil || bundle.Secrets == nil || bundle.Validate(contract) != nil ||
		!bytes.Equal(bundle.Certs.OS.Crt, ca) {
		return nil, errConfig
	}
	in, err := generate.NewInput(t.object.GetName(), "", constants.DefaultKubernetesVersion,
		generate.WithVersionContract(contract), generate.WithSecretsBundle(bundle),
		generate.WithInstallDisk(h.disk), generate.WithInstallImage(installer[h.arch]),
		generate.WithAdditionalSubjectAltNames([]string{t.node.Address}), generate.WithClusterDiscovery(false))
	if err != nil {
		return nil, errConfig
	}
	// The self-contained Talos identity carries its own CA. No etcd or
	// Kubernetes control plane is generated or bootstrapped.
	cfg, err := in.Config(machine.TypeControlPlane)
	if err != nil || cfg.UnattendedInstallConfig() == nil {
		return nil, errConfig
	}
	wg := t.link(t.node.Topology.Peers)
	wg.WireguardPrivateKey = base64.StdEncoding.EncodeToString(nodePrivate)
	return t.configuration(h, wg, cfg.Documents())
}
