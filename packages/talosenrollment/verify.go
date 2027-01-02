package talosenrollment

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"net/netip"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/network/topology"
	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment/internal/linuxhost"
)

func platform(o *talos.Observation) error {
	if !talos.ValidUUID(o.BootID) || !talos.ValidUUID(o.UUID) {
		return unknown("invalid Talos hardware or boot identity")
	}
	if o.Release != linuxhost.Version || !o.Metal || images[o.Arch] == "" {
		return blocked("expected Talos %s on a supported metal platform, automatic upgrade is unavailable", linuxhost.Version)
	}
	return nil
}

func partition(disk, path string) bool {
	if disk == "" {
		return false
	}
	if last := disk[len(disk)-1]; last >= '0' && last <= '9' {
		disk += "p"
	}
	index, ok := strings.CutPrefix(path, disk)
	n, err := strconv.Atoi(index)
	return ok && err == nil && n > 0 && n <= 128 && strconv.Itoa(n) == index
}

func verifyBoot(o *talos.Observation, boot *attempt) error {
	return verifyInstalled(o, boot, nil)
}

func verifyInstalled(o *talos.Observation, boot *attempt, staged []byte) error {
	if err := platform(o); err != nil {
		return err
	}
	if o.Stage != "running" || o.InstallPhase != "installed" {
		return blocked("waiting for an installed Talos boot (%s, %s)", o.Stage, o.InstallPhase)
	}
	if !o.RBAC {
		return blocked("Talos API role enforcement unavailable")
	}
	if !strings.HasPrefix(o.SystemDisk, "/dev/") {
		return unknown("missing system disk")
	}
	var size uint64
	for _, disk := range o.Disks {
		if disk.Path != o.SystemDisk {
			continue
		}
		if size != 0 || !disk.Writable || disk.Layered || disk.Size == 0 {
			return blocked("ambiguous or unsupported Talos system disk")
		}
		size = disk.Size
	}
	if size == 0 {
		return unknown("system disk missing from disk inventory")
	}
	for _, id := range []string{"STATE", "EPHEMERAL"} {
		v := o.Volumes[id]
		if !v.Ready || !v.Partition || !partition(o.SystemDisk, v.Path) || v.Parent != "" && v.Parent != o.SystemDisk {
			return unknown("cannot verify %s on the Talos system disk", id)
		}
	}
	if o.Volumes["STATE"].Path == o.Volumes["EPHEMERAL"].Path {
		return unknown("ambiguous Talos volume layout")
	}
	if boot != nil {
		f := boot.facts
		if o.BootID == f.BootID || !strings.EqualFold(o.UUID, f.Identity.UUID) ||
			o.Arch != f.Arch || o.SystemDisk != f.Identity.Disk || size != uint64(f.Identity.Bytes) || !uplinkMatches(o, f) {
			return blocked("installed boot does not match the approved machine and disk")
		}
	}
	if o.Image != images[o.Arch] {
		return blocked("installed image differs from the pinned installer")
	}
	// main's initial STATE boot can expose only active version 1. Later
	// active-only records may be a trial, and staged edits must survive.
	if len(o.Persistent) == 0 && o.ActiveVersion != "1" || len(o.Persistent) > 0 && !bytes.Equal(o.Active, o.Persistent) && !bytes.Equal(o.Persistent, staged) {
		return unknown("active and persistent Talos configuration are not a stable baseline")
	}
	return nil
}

// An alias or MAC collision is ambiguous even on an inactive interface.
func physicalUplink(o *talos.Observation) (string, talos.Link, bool) {
	var found string
	for name, l := range o.Links {
		if name == "uplink0" {
			return "", talos.Link{}, false
		}
		if l.Alias != "uplink0" {
			continue
		}
		if found != "" || l.Index == 0 || !l.Physical || !l.Up || l.State != "up" || l.MAC == "" || l.PermanentMAC != "" && l.PermanentMAC != l.MAC {
			return "", talos.Link{}, false
		}
		found = name
	}
	uplink := o.Links[found]
	for name, l := range o.Links {
		if name != found && (l.MAC == uplink.MAC || l.PermanentMAC == uplink.MAC || l.Index == uplink.Index) {
			return "", talos.Link{}, false
		}
	}
	return found, uplink, found != ""
}

func uplinkMatches(o *talos.Observation, f linuxhost.Facts) bool {
	name, l, ok := physicalUplink(o)
	if !ok || l.MAC != f.Identity.MAC {
		return false
	}
	for _, a := range o.Addresses {
		if a.Link == name && a.Index == l.Index && a.Prefix.Addr().String() == f.GuestAddress && a.Prefix.Bits() == f.Link.PrefixLength {
			return true
		}
	}
	return false
}

// A matching CA alone identifies a cluster. Require the exact machine,
// configured WireGuard identity and hardware-backed uplink on this boot.
func (t *target) verifyIdentity(o *talos.Observation, docs, base documents) error {
	want, actual := child(base.find("", ""), "machine"), child(docs.find("", ""), "machine")
	for _, field := range []string{"type", "token", "ca"} {
		if want[field] == nil || !reflect.DeepEqual(want[field], actual[field]) {
			return blocked("Talos machine type or trust material differs from TalosConfiguration/%s", t.Configuration)
		}
	}
	if !reflect.DeepEqual(base.find("DiscoveryIdentityConfig", ""), docs.find("DiscoveryIdentityConfig", "")) ||
		!slices.Contains(list(actual, "certSANs"), any(t.node.Address)) ||
		o.MachineType != text(want, "type") || o.Hostname != t.Machine && o.FQDN != t.Machine ||
		text(docs.find("HostnameConfig", ""), "hostname") != t.Machine ||
		!reflect.DeepEqual(docs.find("UnattendedInstallConfig", ""), diskConfig(o.Arch, o.SystemDisk)) {
		return blocked("cluster, hostname, certificate address or install selector mismatch")
	}
	_, uplink, ok := physicalUplink(o)
	if !ok || !reflect.DeepEqual(alias(uplink.MAC), docs.find("LinkAliasConfig", "uplink0")) {
		return blocked("expected a single active physical uplink matching the stored MAC")
	}
	return nil
}

// Reconstruct the owned interface from its public peer declarations. Check
// the stored private key locally without resolving the host Credential.
func storedView(node network.View, wg object) (network.View, error) {
	key, public, err := topology.ParsePrivateKey([]byte(text(wg, "privateKey")))
	clear(key)
	if err != nil || public != node.PublicKey {
		return network.View{}, blocked("installed WireGuard identity differs from NetworkMember")
	}
	node.Topology.Peers = nil
	for _, entry := range list(wg, "peers") {
		p, _ := entry.(object)
		peer := network.Peer{PublicKey: text(p, "publicKey"), Endpoint: text(p, "endpoint")}
		for _, raw := range list(p, "allowedIPs") {
			s, _ := raw.(string)
			ip, err := netip.ParsePrefix(s)
			if err != nil || ip.Bits() != 32 || !node.Subnet.Contains(ip.Addr()) {
				return network.View{}, blocked("unexpected WireGuard destination")
			}
			peer.AllowedIPs = append(peer.AllowedIPs, s)
		}
		node.Topology.Peers = append(node.Topology.Peers, peer)
	}
	return node, nil
}

// Even during an edit, require the expected interface identity, address and
// absence of conflicting routes. Peers and routes may still be converging.
func checkLink(o *talos.Observation, node network.View, requireConvergence bool) error {
	link := o.Links["wg0"]
	if link.Kind != "wireguard" || link.Type != "nohdr" || link.Index == 0 || link.MTU != mtu || link.PublicKey != node.PublicKey ||
		link.Flags != "UP,POINTTOPOINT,RUNNING,NOARP,LOWER_UP" || link.State != "up" && link.State != "unknown" || link.ListenPort <= 0 ||
		link.FirewallMark != 0 {
		return unknown("live wg0 interface identity or settings differ from the expected configuration")
	}
	for name, other := range o.Links {
		if name != "wg0" && (other.Index == link.Index || other.PublicKey == node.PublicKey) {
			return unknown("ambiguous WireGuard link identity")
		}
	}
	if node.Endpoint != "" {
		ep, err := netip.ParseAddrPort(node.Endpoint)
		if err != nil || int(ep.Port()) != link.ListenPort {
			return unknown("live WireGuard port mismatch")
		}
	}
	addresses := 0
	for _, a := range o.Addresses {
		if a.Link != "wg0" && a.Index != link.Index && !node.Subnet.Contains(a.Prefix.Addr()) && !node.Subnet.Contains(a.Local) {
			continue
		}
		if a.Link != "wg0" || a.Index != link.Index || a.Prefix.String() != node.Topology.Address ||
			a.Local.IsValid() && a.Local != a.Prefix.Addr() || a.Scope != "global" || a.Flags != "permanent" {
			return unknown("live WireGuard address mismatch")
		}
		addresses++
	}
	if addresses != 1 {
		return unknown("missing or ambiguous WireGuard address")
	}
	if requireConvergence {
		if err := checkPeers(link.Peers, node.Topology.Peers); err != nil {
			return err
		}
	}
	routes := map[string]bool{}
	for _, p := range node.Topology.Peers {
		for _, ip := range p.AllowedIPs {
			routes[ip] = true
		}
	}
	for _, r := range o.Routes {
		for _, hop := range r.NextHops {
			if hop.Link == "wg0" || node.Subnet.Contains(hop.Gateway) {
				return unknown("competing multipath WireGuard route")
			}
		}
		if r.Link != "wg0" && r.Index != link.Index && !node.Subnet.Contains(r.Gateway) && !(r.Destination.Bits() > 0 && node.Subnet.Overlaps(r.Destination)) {
			continue
		}
		dst := r.Destination.String()
		if r.Link != "wg0" || r.Index != link.Index || r.Gateway.IsValid() || len(r.NextHops) > 0 {
			return unknown("conflicting live WireGuard route")
		}
		if r.Table == "local" && r.Protocol == "kernel" {
			if dst == node.Topology.Address && r.Type == "local" && r.Scope == "host" && (!r.Source.IsValid() || r.Source.String() == node.Address) ||
				dst == "ff00::/8" && r.Type == "multicast" && r.Scope == "global" && !r.Source.IsValid() {
				continue
			}
		}
		if !routes[dst] || r.Source.String() != node.Address || r.Table != "main" || r.Type != "unicast" ||
			r.Protocol != "static" || r.Scope != "link" || r.Priority != 1024 || r.Flags != 0 {
			return unknown("unexpected or conflicting live WireGuard route to %s", dst)
		}
		delete(routes, dst)
	}
	if requireConvergence && len(routes) > 0 {
		return unknown("missing live WireGuard routes")
	}
	return nil
}

func checkPeers(live []talos.Peer, desired []network.Peer) error {
	if len(live) != len(desired) {
		return unknown("wg0 peer count: expected %d, observed %d", len(desired), len(live))
	}
	seen := map[string]bool{}
	for _, p := range desired {
		// Identify the peer by its routes without printing key material.
		label := "wg0 peer for " + strings.Join(p.AllowedIPs, ", ")
		found := false
		for _, actual := range live {
			if actual.PublicKey != p.PublicKey {
				continue
			}
			if found {
				return unknown("%s: duplicate live peer", label)
			}
			found = true
			if actual.Preshared {
				return unknown("%s: unexpected preshared key configured", label)
			}
			if len(actual.AllowedIPs) != len(p.AllowedIPs) {
				return unknown("%s: allowed IP count: expected %d, observed %d", label, len(p.AllowedIPs), len(actual.AllowedIPs))
			}
			// Passive peers can learn a roaming endpoint but do not send keepalives.
			var keepalive time.Duration
			if p.Endpoint != "" {
				if actual.Endpoint != p.Endpoint {
					return unknown("%s: endpoint: expected %s, observed %q", label, p.Endpoint, actual.Endpoint)
				}
				keepalive = 25 * time.Second
			}
			if actual.Keepalive != keepalive {
				return unknown("%s: persistent keepalive: expected %s, observed %s", label, keepalive, actual.Keepalive)
			}
			for _, ip := range actual.AllowedIPs {
				if !slices.Contains(p.AllowedIPs, ip.String()) || seen[ip.String()] {
					return unknown("%s: unexpected or duplicate allowed IP %s", label, ip)
				}
				seen[ip.String()] = true
			}
		}
		if !found {
			return unknown("%s: missing live peer", label)
		}
	}
	return nil
}

func normalizedNetwork(v network.View, key string) (documents, error) {
	docs, err := wireguardDocs(v, key, "")
	if err != nil {
		return nil, err
	}
	raw, err := docs.build()
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	return parse(raw)
}

// Current owns the default discovery service. Other named services and
// unrelated machine features are preserved.
func reconcileDiscovery(docs, base documents) (documents, bool, error) {
	want := base.find("DiscoveryServiceConfig", "default")
	if want == nil {
		return nil, false, blocked("missing Talos discovery configuration")
	}
	actual := docs.find("DiscoveryServiceConfig", "default")
	changed := !reflect.DeepEqual(actual, want)
	if actual == nil {
		docs = append(docs, want)
	} else if changed {
		clear(actual)
		maps.Copy(actual, want)
	}
	machine := child(docs.find("", ""), "machine")
	features := child(machine, "features")
	wantedFeatures := child(child(base.find("", ""), "machine"), "features")
	if wantedFeatures["trustdCheckExtKeyUsage"] == true && features["trustdCheckExtKeyUsage"] != true {
		if features == nil {
			features = object{}
			machine["features"] = features
		}
		features["trustdCheckExtKeyUsage"] = true
		changed = true
	}
	return docs, changed, nil
}

// Only replace a known owned baseline. No live edit migrates an identity,
// removes a peer on incomplete publication or rewrites unrelated documents.
func (t *target) compare(ctx context.Context, o *talos.Observation) ([]byte, error) {
	docs, err := parse(o.Active)
	if err != nil {
		return nil, err
	}
	base, err := parse(t.config)
	if err != nil {
		return nil, err
	}
	if err = t.verifyIdentity(o, docs, base); err != nil {
		return nil, err
	}
	wg := docs.find("WireguardConfig", "wg0")
	before, err := storedView(t.node, wg)
	if err != nil {
		return nil, err
	}
	baseline, err := normalizedNetwork(before, text(wg, "privateKey"))
	if err != nil {
		return nil, err
	}
	for _, expected := range baseline {
		if !reflect.DeepEqual(docs.find(text(expected, "kind"), text(expected, "name")), expected) {
			return nil, blocked("unrecognized stored %s settings", text(expected, "kind"))
		}
	}
	if t.selection.Kubernetes != "" {
		uplink, _, _ := physicalUplink(o)
		for _, a := range o.Addresses {
			if a.Link == uplink {
				if err = checkRanges(base, a.Prefix); err != nil {
					return nil, err
				}
			}
		}
	}
	withdrawn := false
	if t.retired != "" {
		before := len(docs)
		docs = slices.DeleteFunc(docs, func(d object) bool { return retiredHost(d, t.retired) })
		withdrawn = len(docs) != before
	}
	docs, componentsChanged, err := t.reconcileComponents(docs, base)
	if err != nil {
		return nil, err
	}
	docs, discoveryChanged, err := reconcileDiscovery(docs, base)
	if err != nil {
		return nil, err
	}
	docs, ingressChanged, err := t.ingress.reconcile(docs, base, t.node)
	if err != nil {
		return nil, err
	}
	topologyChanged := !reflect.DeepEqual(before.Topology, t.node.Topology)
	if !withdrawn && !topologyChanged && !discoveryChanged && !ingressChanged && !componentsChanged {
		return nil, checkLink(o, t.node, true)
	}
	if topologyChanged {
		if err = t.updateTopology(ctx, docs, before); err != nil {
			return nil, err
		}
	}
	if err = checkLink(o, t.node, false); err != nil {
		return nil, err
	}
	data, err := docs.build()
	if err != nil {
		return nil, err
	}
	encoded, err := parse(data)
	if err != nil || !reflect.DeepEqual(docs, encoded) {
		clear(data)
		return nil, blocked("cannot preserve the exact unrelated configuration during a Talos edit")
	}
	if bytes.Equal(data, o.Active) {
		clear(data)
		return nil, fmt.Errorf("Talos did not encode the planned configuration change")
	}
	return data, nil
}

func (t *target) updateTopology(ctx context.Context, docs documents, before network.View) error {
	for _, peer := range before.Topology.Peers {
		if !slices.ContainsFunc(t.node.Topology.Peers, func(p network.Peer) bool {
			return p.PublicKey == peer.PublicKey && p.Endpoint == peer.Endpoint &&
				!slices.ContainsFunc(peer.AllowedIPs, func(ip string) bool { return !slices.Contains(p.AllowedIPs, ip) })
		}) {
			return blocked("wg0 peer for %s: removal or replacement requires confirmed withdrawal and recovery access", strings.Join(peer.AllowedIPs, ", "))
		}
	}
	key, err := privateKey(ctx, t.node)
	if err != nil {
		return err
	}
	defer clear(key)
	want, err := normalizedNetwork(t.node, string(bytes.TrimSpace(key)))
	if err != nil {
		return err
	}
	for i, d := range docs {
		if replacement := want.find(text(d, "kind"), text(d, "name")); replacement != nil {
			docs[i] = replacement
		}
	}
	return nil
}
