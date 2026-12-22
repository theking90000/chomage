package profile

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"filippo.io/age"
	"fmt"
	"net/netip"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/networking"
)

var errTunnel = errors.New("invalid or duplicate WireGuard identity")

func wireKey(recipients ...age.Recipient) (coreapi.Key, error) {
	private, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return coreapi.Key{}, err
	}
	raw := private.Bytes()
	defer clear(raw)
	return seal("wireguard", raw, recipients...)
}

func (s *Session) addWire(name string, raw []byte, seen map[string]bool) error {
	pub, err := networking.PublicKey(raw)
	if err != nil || seen[pub] {
		return errTunnel
	}
	seen[pub] = true
	s.public[name] = pub
	s.wire[name] = raw
	return nil
}

func (s *Session) NewWireKey(name string) (resources.Resource[coreapi.Key], error) {
	if _, exists := s.ring[name]; exists {
		return resources.Resource[coreapi.Key]{}, errors.New("Key name already in use")
	}
	k, err := wireKey(s.master.Recipient(), s.operator.Recipient())
	if err != nil {
		return resources.Resource[coreapi.Key]{}, err
	}
	return distribution.NewResource("Key", name, k), nil
}

func (s *Session) tunnelKey(c instance.Config, name string) ([]byte, error) {
	if c.Tunnel == nil {
		return nil, errTunnel
	}
	for _, member := range c.NetworkMembers {
		if member.Machine == name && member.Network == c.Tunnel.Name && s.public[member.Key] == c.Tunnel.Peers[name].PublicKey {
			return bytes.Clone(s.wire[member.Key]), nil
		}
	}
	return nil, errTunnel
}

// RelayPolicy is a public projection for an external peer. A listening
// member's Key is its public key. An indirect peer needs no key here.
type RelayPolicy struct {
	Local     string
	PublicKey string
	Members   networkplan.Topology
}

const RelayComment = "# Chomage relays "

// WireGuardConfig derives only the local and direct peer keys offline.
// The caller must clear the returned wg-quick file.
func WireGuardConfig(root, name string) ([]byte, error) {
	c, ring, err := readDesired(root)
	if err != nil {
		return nil, err
	}
	member, ok := c.NetworkMembers[name]
	if !ok {
		return nil, errors.New("NetworkMember not found in the instance checkout")
	}
	if member.Machine != "" {
		return nil, errors.New("only external NetworkMembers can be exported, this member belongs to a Machine")
	}
	plan, err := c.NetworkInputs().Plan(member.Network, ring)
	if err != nil {
		return nil, err
	}
	links, err := plan.Members.Links(member.Address)
	if err != nil {
		return nil, err
	}
	master, err := unlockMaster(ring)
	if err != nil {
		return nil, err
	}
	private, err := decrypt(ring[member.Key], master, 2)
	defer clear(private)
	if err != nil {
		return nil, errTunnel
	}
	local, err := networking.PublicKey(private)
	if err != nil {
		return nil, errTunnel
	}
	seen := map[string]bool{local: true}
	policy := RelayPolicy{Local: member.Address, PublicKey: local, Members: networkplan.Topology{}}
	for ip, m := range plan.Members {
		policy.Members[ip] = networkingapi.NetworkMember{Address: ip, Endpoint: m.Endpoint, Relay: m.Relay, Routes: m.Routes}
	}
	var peers strings.Builder
	for _, link := range links {
		raw, err := decrypt(ring[link.Peer.Key], master, 2)
		public, e := networking.PublicKey(raw)
		clear(raw)
		if err != nil || e != nil || seen[public] {
			return nil, errTunnel
		}
		seen[public] = true
		remote := policy.Members[link.Peer.Address]
		remote.Key = public
		policy.Members[remote.Address] = remote
		fmt.Fprintf(&peers, "\n[Peer]\nPublicKey = %s\n", public)
		if link.Peer.Endpoint != "" {
			fmt.Fprintf(&peers, "Endpoint = %s\n", link.Peer.Endpoint)
		}
		fmt.Fprintf(&peers, "AllowedIPs = %s\n", strings.Join(link.AllowedIPs, ", "))
		if link.Peer.Endpoint != "" {
			peers.WriteString("PersistentKeepalive = 25\n")
		}
	}
	var header []byte
	if member.Endpoint == "" && len(plan.Members.Relays()) > 1 && len(links)+1 < len(plan.Members) {
		data, err := json.Marshal(policy)
		if err != nil {
			return nil, errTunnel
		}
		header = fmt.Appendf(nil, "%s%s\n", RelayComment, data)
	}
	cfg := make([]byte, 0, len(header)+256+peers.Len())
	cfg = fmt.Appendf(append(cfg, header...), "[Interface]\nAddress = %s/32\n", member.Address)
	if member.Endpoint != "" {
		cfg = fmt.Appendf(cfg, "ListenPort = %d\n", netip.MustParseAddrPort(member.Endpoint).Port())
	}
	cfg = append(cfg, "PrivateKey = "...)
	cfg = base64.StdEncoding.AppendEncode(cfg, private)
	return append(append(cfg, '\n'), peers.String()...), nil
}

// OperatorKey implements the existing WireGuard client interface. It is the
// recovery peer, independent of the cluster's age decryption identity.
func (s *Session) OperatorKey(c instance.Config) ([]byte, error) {
	if c.Tunnel == nil || c.Tunnel.Operator == nil || !s.matches(c) || c.Tunnel.Operator.PublicKey != s.public["recovery-wireguard"] {
		return nil, errTunnel
	}
	return bytes.Clone(s.wire["recovery-wireguard"]), nil
}

func (s *Session) WithNetworks(raw []byte, c instance.Config, host string, observed *networking.WireGuard) ([]byte, error) {
	if !s.matches(c) {
		return nil, errDesired
	}
	return talosconfig.WithNetworks(raw, c, host, observed, s.wire)
}

func (s *Session) ExistingNetworks(raw []byte, c instance.Config, host, prepared string, observed *networking.WireGuard) ([]byte, error) {
	if prepared == "" {
		return s.WithNetworks(raw, c, host, observed)
	}
	if !s.matches(c) || s.runtime.Tunnel == nil {
		return nil, errDesired
	}
	return talosconfig.ExistingNetworks(raw, c, host, observed, s.wire, prepared, s.runtime.Tunnel.Peers[prepared])
}

// PeerChange uses the verified in-memory subset. The caller clears Payload.
func (s *Session) PeerChange(ctx context.Context, c instance.Config, host string, current []byte) (talosconfig.PeerChange, error) {
	if c.Cluster.Trust.Pending != instance.Prepared || c.Cluster.Trust.Joining == "" || c.Cluster.Trust.Joining == host ||
		c.Tunnel == nil || c.Tunnel.Peers[host].Address == "" || !s.installationMatches(c) {
		return talosconfig.PeerChange{}, errDesired
	}
	key, err := s.tunnelKey(c, host)
	if err != nil {
		return talosconfig.PeerChange{}, err
	}
	defer clear(key)
	return talosconfig.PlanPeerChange(ctx, c, host, current, key, s.files["talos-secrets.yaml"], s.wire)
}
