package talosconfig

import (
	"context"
	"reflect"
	"slices"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/networking"
)

// PeerChange describes one existing machine. Payload is a full private
// configuration, including signers on a control plane. Clear it after use.
type PeerChange struct {
	Previous, Desired [32]byte
	Payload           []byte
}

// PlanPeerChange regenerates both sides of one prepared worker enrollment
// offline. The caller authenticates the checkpoint, private key and secrets,
// authorizes dispatch, and compares both live and persistent readbacks using
// ConfigDigest. No live configuration is used to construct the payload.
func PlanPeerChange(ctx context.Context, c intent.Config, name string, private, secrets []byte) (PeerChange, error) {
	if err := ctx.Err(); err != nil {
		return PeerChange{}, err
	}
	trust := c.Cluster.Trust
	if c.Tunnel == nil || trust.Pending != intent.Prepared || trust.Joining == "" || c.ValidateCredentials() != nil {
		return PeerChange{}, errRequest
	}
	before, after, err := c.JoinNetworks()
	if err != nil || before.Machines[name].Role == "" {
		return PeerChange{}, errRequest
	}
	previousMesh, err := TunnelMesh(before)
	if err != nil {
		return PeerChange{}, err
	}
	desiredMesh, err := TunnelMesh(after)
	if err != nil {
		return PeerChange{}, err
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
	render := func(view intent.Config, mesh networking.Mesh) ([]byte, error) {
		r, err := enrolledRequest(view, name, mesh)
		if err != nil {
			return nil, err
		}
		r, err = r.withNetwork(mesh, name, private)
		if err != nil {
			return nil, err
		}
		defer clear(r.NetworkPatch)
		r.Secrets = secrets
		return Generate(ctx, r)
	}
	previous, err := render(before, previousMesh)
	if err != nil {
		return PeerChange{}, err
	}
	defer clear(previous)
	desired, err := render(after, desiredMesh)
	if err != nil {
		return PeerChange{}, err
	}
	change, err := verifyPeerChange(previous, desired, c, name, previousMesh)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		clear(desired)
		return PeerChange{}, err
	}
	return change, nil
}

func verifyPeerChange(previous, desired []byte, c intent.Config, name string, mesh networking.Mesh) (PeerChange, error) {
	oldDocs, err := configDocuments(previous)
	if err != nil {
		return PeerChange{}, err
	}
	newDocs, err := configDocuments(desired)
	if err != nil {
		return PeerChange{}, err
	}
	oldHash, err := digestDocuments(oldDocs)
	if err != nil {
		return PeerChange{}, err
	}
	newHash, err := digestDocuments(newDocs)
	if err != nil {
		return PeerChange{}, err
	}
	// Generate verified both configurations against their own full
	// inventories. Independently subtract only the exact additions to the
	// new documents and require equality everywhere else.
	joining := c.Tunnel.Peers[c.Cluster.Trust.Joining]
	if oldHash == newHash || !subtractPeer(newDocs, mesh, name, joining) || !reflect.DeepEqual(oldDocs, newDocs) {
		return PeerChange{}, errVerify
	}
	return PeerChange{Previous: oldHash, Desired: newHash, Payload: desired}, nil
}

func subtractPeer(docs map[string]object, previous networking.Mesh, name string, join intent.TunnelPeer) bool {
	wg := docs["WireguardConfig/wg0"]
	host := join.Address + "/32"
	route := object{"destination": host, "source": previous.Nodes[name].Tunnel.String()}
	if !subtractOne(wg, "routes", route) || !subtractIngress(docs, "overlay", "udp", hubOverlayPort, host) {
		return false
	}
	if name != previous.Hub {
		// Spokes route other workers through their single existing hub.
		peers := members(wg, "peers")
		return len(peers) == 1 && peers[0]["publicKey"] == previous.Nodes[previous.Hub].PublicKey &&
			subtractOne(peers[0], "allowedIPs", host)
	}
	if !subtractOne(wg, "peers", object{"publicKey": join.PublicKey, "allowedIPs": []any{host}}) ||
		!subtractIngress(docs, "trustd", "tcp", 50001, host) ||
		!subtractIngress(docs, "kube-api", "tcp", 6443, host) {
		return false
	}
	if previous.Operator != nil {
		// Roaming operators already require the UDP listener. Its rule
		// must survive adding a worker byte for byte.
		return true
	}
	for _, source := range previous.TransportCIDRs {
		if source.Addr().String() == join.Source {
			return true // Existing NAT source. The transport rule must be unchanged.
		}
	}
	return subtractIngress(docs, "wireguard", "udp", int(previous.Endpoint.Port()), join.Source+"/32")
}

func subtractIngress(docs map[string]object, label, protocol string, port int, source string) bool {
	name := "chomage-" + label
	id := "NetworkRuleConfig/" + name
	rule := docs[id]
	selector := object{"protocol": protocol, "ports": []any{port}}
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
