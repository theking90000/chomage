package profile

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/networking"
)

const (
	tunnelFile   = "wireguard.json"
	operatorSlot = "operator"
)

var errTunnel = errors.New("tunnel membership or keys differ from the encrypted Key resources, recover the matching revision before continuing")

func newTunnelKey() ([]byte, string, error) {
	private, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", err
	}
	raw := private.Bytes()
	public, err := networking.PublicKey(raw)
	if err != nil {
		clear(raw)
		return nil, "", err
	}
	return raw, public, nil
}

// The Key resource name is random and unrelated to any provider or
// hardware identifier. Ownership follows the authenticated public key.
func newSlot() string {
	var id [16]byte
	rand.Read(id[:])
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

// Assign the hub first, then workers in stable name order. Existing leases
// and private keys survive additions, including names sorting before the hub.
func assignTunnel(c intent.Config, files map[string][]byte) (*intent.Tunnel, []byte, error) {
	t := c.Tunnel
	if t == nil || len(t.Peers) == len(c.Machines) {
		return t, nil, nil
	}
	keys, err := tunnelKeys(c, files)
	if err != nil {
		return nil, nil, err
	}
	if keys == nil {
		keys = map[string][]byte{}
	}
	defer wipe(keys)
	add := func(name string) error {
		slot := newSlot()
		if keys[slot] != nil {
			return errTunnel
		}
		raw, public, err := newTunnelKey()
		if err != nil {
			return err
		}
		keys[slot] = raw
		t, err = t.WithPeer(name, public, "")
		return err
	}
	if len(t.Peers) == 0 {
		if err := add(t.Hub); err != nil {
			return nil, nil, err
		}
		address, err := t.OperatorAddress()
		if err != nil {
			return nil, nil, err
		}
		raw, public, err := newTunnelKey()
		if err != nil {
			return nil, nil, err
		}
		keys[operatorSlot] = raw
		t.Operator = &intent.TunnelPeer{Address: address, PublicKey: public}
	}
	for _, name := range c.Names() {
		if _, ok := t.Peers[name]; ok {
			continue
		}
		if t.Operator == nil {
			return nil, nil, errors.New("legacy Tunnel cannot accept a roaming worker without changing hub access")
		}
		if err := add(name); err != nil {
			return nil, nil, err
		}
	}
	data, err := json.Marshal(keys)
	return t, data, err
}

// Decode the complete assigned inventory even when the caller uses only
// some peers. An omitted or substituted peer cannot be hidden in a subset.
func tunnelKeys(c intent.Config, files map[string][]byte) (map[string][]byte, error) {
	raw, present := files[tunnelFile]
	if c.Tunnel == nil || len(c.Tunnel.Peers) == 0 {
		if present || c.Tunnel != nil && (c.Tunnel.Operator != nil || c.Tunnel.Peers != nil) {
			return nil, errTunnel
		}
		return nil, nil
	}
	operator := c.Tunnel.Operator
	count := len(c.Tunnel.Peers)
	if operator != nil {
		count++
	}
	var keys map[string][]byte
	if !present || json.Unmarshal(raw, &keys) != nil || len(keys) != count {
		wipe(keys)
		return nil, errTunnel
	}
	normalized, err := json.Marshal(keys)
	defer clear(normalized)
	if err != nil || !bytes.Equal(normalized, raw) {
		wipe(keys)
		return nil, errTunnel
	}
	if operator != nil {
		address, addrErr := c.Tunnel.OperatorAddress()
		private := keys[operatorSlot]
		pub, keyErr := networking.PublicKey(private)
		if addrErr != nil || keyErr != nil || operator.Address != address || operator.PublicKey != pub || operator.Source != "" {
			wipe(keys)
			return nil, errTunnel
		}
		encoded := base64.StdEncoding.AppendEncode(nil, private)
		defer clear(encoded)
		for filename, data := range files {
			if filename != tunnelFile && (bytes.Contains(data, private) || bytes.Contains(data, encoded)) {
				wipe(keys)
				return nil, errTunnel
			}
		}
	}
	owners := map[string]string{}
	for slot, key := range keys {
		if slot == operatorSlot && operator != nil {
			continue
		}
		pub, err := networking.PublicKey(key)
		if err != nil || !intent.UUID(slot) || owners[pub] != "" {
			wipe(keys)
			return nil, errTunnel
		}
		owners[pub] = slot
	}
	for name, p := range c.Tunnel.Peers {
		slot := owners[p.PublicKey]
		if slot == "" || c.Cluster.Trust != (intent.Trust{}) && c.Machines[name].Identity.UUID != slot ||
			operator != nil && (p.Address == operator.Address || p.PublicKey == operator.PublicKey) {
			wipe(keys)
			return nil, errTunnel
		}
		delete(owners, p.PublicKey)
	}
	return keys, nil
}

func (s *Session) tunnelKey(c intent.Config, name string) ([]byte, error) {
	if c.Tunnel == nil {
		return nil, nil
	}
	keys, err := tunnelKeys(s.inventory(c), s.files)
	if err != nil {
		return nil, err
	}
	defer wipe(keys)
	for slot, private := range keys {
		if slot == operatorSlot {
			continue
		}
		if pub, err := networking.PublicKey(private); err == nil && pub == c.Tunnel.Peers[name].PublicKey {
			return bytes.Clone(private), nil
		}
	}
	return nil, errTunnel
}

// OperatorKey returns a fresh copy. The caller clears the private scalar.
func (s *Session) OperatorKey(c intent.Config) ([]byte, error) {
	if c.Tunnel == nil || c.Tunnel.Operator == nil || !s.matches(c) {
		return nil, errTunnel
	}
	keys, err := tunnelKeys(s.inventory(c), s.files)
	if err != nil {
		return nil, err
	}
	defer wipe(keys)
	return bytes.Clone(keys[operatorSlot]), nil
}

func checkTunnel(c intent.Config, files map[string][]byte) error {
	keys, err := tunnelKeys(c, files)
	wipe(keys)
	return err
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
