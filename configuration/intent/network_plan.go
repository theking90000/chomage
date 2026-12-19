package intent

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// NetworkPlan contains no private keys. Both readers resolve exactly the
// referenced documents, independent of file order or Kubernetes events.
type NetworkPlan struct {
	Hub, Endpoint string
	Members       map[string]NetworkMember
	Fingerprint   string
}

var ErrNetworkDependency = errors.New("missing network dependency")

func (c Config) PlanNetwork(name string, keys KeySet) (NetworkPlan, error) {
	var p NetworkPlan
	n, ok := c.Networks[name]
	if !ok {
		return p, fmt.Errorf("%w: Network %s", ErrNetworkDependency, name)
	}
	p.Members = map[string]NetworkMember{}
	for id, m := range c.NetworkMembers {
		if m.Network == name {
			p.Members[id] = m
		}
	}
	local := Config{Networks: map[string]Network{name: n}, NetworkMembers: p.Members, Machines: c.Machines}
	// Bind verification to the exact inputs, including key rotations. The
	// controller can do this with encrypted Key objects and no age identity.
	h := sha256.New()
	enc := json.NewEncoder(h)
	enc.Encode(name)
	enc.Encode(n)
	nodes := 0
	relay := false
	for _, id := range slices.Sorted(maps.Keys(p.Members)) {
		m := p.Members[id]
		if m.Machine != "" {
			if _, ok := c.Machines[m.Machine]; !ok {
				return p, fmt.Errorf("%w: Machine %s", ErrNetworkDependency, m.Machine)
			}
			nodes++
		}
		key, ok := keys[m.Key]
		if !ok {
			return p, fmt.Errorf("%w: Key %s", ErrNetworkDependency, m.Key)
		}
		if _, err := key.Ciphertext(); err != nil {
			return p, fmt.Errorf("Key %s has invalid ciphertext", m.Key)
		}
		if m.Endpoint != "" {
			if p.Hub != "" || m.Machine == "" {
				return p, errors.New("only one reachable machine endpoint is supported")
			}
			p.Hub, p.Endpoint, relay = m.Machine, m.Endpoint, m.Relay
		} else if m.Relay {
			return p, errors.New("only the reachable machine can relay traffic")
		}
		enc.Encode(id)
		enc.Encode(m)
		enc.Encode(c.Machines[m.Machine].Address)
		enc.Encode(key.Encrypted)
	}
	if err := local.validateNetworks(keys); err != nil {
		return p, err
	}
	if p.Hub == "" {
		return p, fmt.Errorf("%w: expected a reachable machine endpoint", ErrNetworkDependency)
	}
	if nodes > 2 && !relay {
		return p, errors.New("forwarding between workers requires explicit relay permission")
	}
	p.Fingerprint = fmt.Sprintf("sha256:%x", h.Sum(nil))
	return p, nil
}
