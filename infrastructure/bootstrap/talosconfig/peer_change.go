package talosconfig

import (
	"context"
	"net/netip"
	"reflect"
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/networking"
)

// PeerChange describes one existing machine. Payload is a full private
// configuration, including signers on a control plane. Clear it after use.
type PeerChange struct {
	Previous, Desired [32]byte
	Payload           []byte
}

// PlanPeerChange binds a native desired payload to the authenticated
// configuration on this boot. Only validated uplink settings are reused.
func PlanPeerChange(ctx context.Context, c instance.Config, name string, current, private, secrets []byte, keys map[string][]byte) (PeerChange, error) {
	if err := ctx.Err(); err != nil {
		return PeerChange{}, err
	}
	trust := c.Cluster.Trust
	if c.Tunnel == nil || trust.Pending != instance.Prepared || trust.Joining == "" || c.ValidateCredentials() != nil {
		return PeerChange{}, errRequest
	}
	before, after, err := c.JoinNetworks()
	if err != nil || before.Machines[name].Role == "" {
		return PeerChange{}, errRequest
	}
	// A later admission may run from a different workstation. Reconstruct
	// this host's physical uplink from the authenticated configuration.
	m := after.Machines[name]
	docs, err := configDocuments(current)
	if err != nil {
		return PeerChange{}, err
	}
	link := m.Uplink()
	alias := docs["LinkAliasConfig/"+networking.UplinkAlias]
	if alias != nil {
		if !reflect.DeepEqual(alias, uplinkAlias(m.Identity.MAC)) {
			return PeerChange{}, errNetwork
		}
		link = networking.UplinkAlias
	}
	m.ObservedIPv4, err = installedIPv4(docs, link)
	if err != nil {
		return PeerChange{}, err
	}
	after.Machines[name] = m
	desiredMesh, err := TunnelMesh(after)
	if err != nil {
		return PeerChange{}, err
	}
	if alias == nil {
		// Admission must not migrate an existing name-bound uplink.
		node := desiredMesh.Nodes[name]
		node.MAC = ""
		desiredMesh.Nodes[name] = node
	}
	s, err := parseSecrets(secrets)
	if err != nil {
		return PeerChange{}, err
	}
	os, kube := decodePEM(s.Certs.OS.Crt), decodePEM(s.Certs.K8s.Crt)
	defer clear(os)
	defer clear(kube)
	if !workerCA(os, trust.TalosCA) || !workerCA(kube, trust.KubernetesCA) {
		return PeerChange{}, errInput
	}
	r, err := enrolledRequest(after, name, desiredMesh)
	if err != nil {
		return PeerChange{}, err
	}
	// Peer admission leaves the existing certificate identities unchanged. Retain
	// an explicit uplink SAN only when it matches the verified interface.
	if slices.Contains(list(docs[""], "machine", "certSANs"), any(m.Address)) {
		addr, err := netip.ParseAddr(m.Address)
		if err != nil {
			return PeerChange{}, errNetwork
		}
		r.AdditionalSANs = []netip.Addr{addr}
	}
	r, err = r.withNetwork(desiredMesh, name, private)
	if err != nil {
		return PeerChange{}, err
	}
	defer clear(r.NetworkPatch)
	if err := r.AttachNetworks(after, name, keys); err != nil {
		return PeerChange{}, err
	}
	r.Secrets = secrets
	desired, err := Generate(ctx, r)
	if err != nil {
		return PeerChange{}, err
	}
	change, err := verifyPeerChange(current, desired, before, after, name, trust.Joining, keys)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		clear(desired)
		return PeerChange{}, err
	}
	if change.Previous == change.Desired {
		clear(desired)
	}
	return change, nil
}

// Read only the typed inputs to the native renderer. verifyPeerChange
// checks that every uplink and resolver field survives regeneration.
func installedIPv4(docs map[string]object, name string) (*coreapi.StaticIPv4, error) {
	if docs["DHCPv4Config/"+name] != nil {
		return nil, nil
	}
	link := docs["LinkConfig/"+name]
	addresses, routes := members(link, "addresses"), members(link, "routes")
	if len(addresses) != 1 || !uplink(link, false) {
		return nil, errNetwork
	}
	prefix, err := netip.ParsePrefix(text(addresses[0], "address"))
	if err != nil {
		return nil, errNetwork
	}
	gateway, err := netip.ParseAddr(text(routes[len(routes)-1], "gateway"))
	if err != nil {
		return nil, errNetwork
	}
	ip := &coreapi.StaticIPv4{Prefix: prefix, Gateway: gateway}
	for _, ns := range members(docs["ResolverConfig"], "nameservers") {
		resolver, err := netip.ParseAddr(text(ns, "address"))
		if err != nil {
			return nil, errNetwork
		}
		ip.Resolvers = append(ip.Resolvers, resolver)
	}
	return ip, nil
}

func verifyPeerChange(previous, desired []byte, prior, next instance.Config, name, joining string, keys map[string][]byte) (PeerChange, error) {
	oldHash, err := ConfigDigest(previous)
	if err != nil {
		return PeerChange{}, err
	}
	newDocs, err := configDocuments(desired)
	if err != nil {
		return PeerChange{}, err
	}
	newHash, err := digestDocuments(newDocs)
	if err != nil {
		return PeerChange{}, err
	}
	if oldHash == newHash {
		// Only a fully prepared configuration may be a no-op.
		out, err := networkEdit(previous, next, name, nil, keys)
		defer clear(out)
		if err != nil || out != nil {
			return PeerChange{}, errVerify
		}
		return PeerChange{Previous: oldHash, Desired: newHash}, nil
	}
	// Ordinary edits must already have converged. Do not mix unrelated
	// policy changes into the rollback window for admission.
	pending, err := networkEdit(previous, prior, name, nil, keys)
	defer clear(pending)
	if err != nil || pending != nil {
		return PeerChange{}, errVerify
	}
	mesh, err := TunnelMesh(prior)
	if err != nil {
		return PeerChange{}, err
	}
	observed, err := mesh.WireGuard(name)
	if err != nil {
		return PeerChange{}, err
	}
	updated, err := networkEdit(previous, next, name, &observed, keys)
	defer clear(updated)
	if err != nil || updated == nil {
		return PeerChange{}, errVerify
	}
	expected, err := configDocuments(updated)
	if err != nil || !subtractNodeRules(newDocs, mesh, name, next.Tunnel.Peers[joining], next.Machines[joining].Role == "controlplane") || !reflect.DeepEqual(expected, newDocs) {
		return PeerChange{}, errVerify
	}
	return PeerChange{Previous: oldHash, Desired: newHash, Payload: desired}, nil
}

func subtractNodeRules(docs map[string]object, previous networking.Mesh, name string, join networkplan.WireGuardPeer, controlPlane bool) bool {
	host := join.Address + "/32"
	if !subtractIngress(docs, "overlay", "udp", hubOverlayPort, host) {
		return false
	}
	if controlPlane {
		if !subtractIngress(docs, "apid", "tcp", 50000, host) || !subtractIngress(docs, "kubelet", "tcp", 10250, host) {
			return false
		}
		if previous.Nodes[name].ControlPlane && !subtractPorts(docs, "etcd", "tcp", []any{2379, 2380}, host) {
			return false
		}
	}
	if !previous.Nodes[name].ControlPlane {
		return true
	}
	return subtractIngress(docs, "trustd", "tcp", 50001, host) &&
		subtractIngress(docs, "kube-api", "tcp", 6443, host)
}

func subtractIngress(docs map[string]object, label, protocol string, port int, source string) bool {
	return subtractPorts(docs, label, protocol, []any{port}, source)
}

func subtractPorts(docs map[string]object, label, protocol string, ports []any, source string) bool {
	name := "chomage-" + label
	id := "NetworkRuleConfig/" + name
	rule := docs[id]
	selector := object{"protocol": protocol, "ports": ports}
	if !reflect.DeepEqual(rule["portSelector"], selector) || !subtractOne(rule, "ingress", object{"subnet": source}) {
		return false
	}
	if rule["ingress"] == nil {
		// A new ingress rule can disappear from the comparison only
		// after checking every field in its first complete document.
		if !reflect.DeepEqual(rule, kind("NetworkRuleConfig", object{"name": name, "portSelector": selector})) {
			return false
		}
		delete(docs, id)
	}
	return true
}

func subtractOne(doc object, field string, want any) bool {
	items := list(doc, field)
	found := -1
	for i, item := range items {
		if reflect.DeepEqual(item, want) {
			if found != -1 {
				return false
			}
			found = i
		}
	}
	if found == -1 {
		return false
	}
	if len(items) == 1 {
		delete(doc, field)
	} else {
		doc[field] = slices.Delete(items, found, found+1)
	}
	return true
}
