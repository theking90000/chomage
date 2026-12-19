package profile

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"errors"

	"filippo.io/age"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/networking"
)

var errTunnel = errors.New("invalid or duplicate WireGuard identity")

func wireKey(recipients ...age.Recipient) (intent.Key, error) {
	private, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return intent.Key{}, err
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

func (s *Session) NewWireKey(name string) (intent.Resource[intent.Key], error) {
	if _, exists := s.ring[name]; exists {
		return intent.Resource[intent.Key]{}, errors.New("Key name already in use")
	}
	k, err := wireKey(s.master.Recipient(), s.operator.Recipient())
	if err != nil {
		return intent.Resource[intent.Key]{}, err
	}
	return intent.NewResource("Key", name, k), nil
}

func (s *Session) tunnelKey(c intent.Config, name string) ([]byte, error) {
	if c.Tunnel == nil {
		return nil, nil
	}
	for _, member := range c.NetworkMembers {
		if member.Machine == name && member.Network == c.Tunnel.Name && s.public[member.Key] == c.Tunnel.Peers[name].PublicKey {
			return bytes.Clone(s.wire[member.Key]), nil
		}
	}
	return nil, errTunnel
}

// OperatorKey implements the existing WireGuard client interface. It is the
// recovery peer, independent of the cluster's age decryption identity.
func (s *Session) OperatorKey(c intent.Config) ([]byte, error) {
	if c.Tunnel == nil || c.Tunnel.Operator == nil || !s.matches(c) || c.Tunnel.Operator.PublicKey != s.public["recovery-wireguard"] {
		return nil, errTunnel
	}
	return bytes.Clone(s.wire["recovery-wireguard"]), nil
}

// PeerChange uses the verified in-memory subset. The caller clears Payload.
func (s *Session) PeerChange(ctx context.Context, c intent.Config, host string) (talosconfig.PeerChange, error) {
	if c.Cluster.Trust.Pending != intent.Prepared || c.Cluster.Trust.Joining == "" || c.Cluster.Trust.Joining == host ||
		c.Tunnel == nil || c.Tunnel.Peers[host].Address == "" || !s.installationMatches(c) {
		return talosconfig.PeerChange{}, errDesired
	}
	key, err := s.tunnelKey(c, host)
	if err != nil {
		return talosconfig.PeerChange{}, err
	}
	defer clear(key)
	return talosconfig.PlanPeerChange(ctx, c, host, key, s.files["talos-secrets.yaml"])
}
