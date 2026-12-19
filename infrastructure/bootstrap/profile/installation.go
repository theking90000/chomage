package profile

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"net/netip"
	"reflect"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
)

var errDesired = errors.New("instance differs from the verified declarations or encrypted Key resources")

// MachineSSH returns a temporary copy for Debian enrollment only.
func (s *Session) MachineSSH() []byte {
	return bytes.Clone(s.files["ssh"])
}

func (s *Session) inventory(fallback intent.Config) intent.Config {
	if s.desired != nil {
		return *s.desired
	}
	return fallback
}

func (s *Session) matches(c intent.Config) bool {
	if s == nil || s.cluster != c.Cluster.Name || len(s.files) == 0 {
		return false
	}
	full := s.inventory(c)
	if !owns(full, s.files) || checkTunnel(full, s.files) != nil {
		return false
	}
	if s.desired == nil || reflect.DeepEqual(full, c) {
		return true
	}
	return s.runtimeSubset(full, c)
}

// A runtime projection can resolve unknown hardware and omit waiting
// workers. It cannot change a reviewed constraint, endpoint or key.
func (s *Session) runtimeSubset(full, c intent.Config) bool {
	pins, err := signerPins(s.files)
	t := c.Cluster.Trust
	if err != nil || t.TalosCA != pins.TalosCA || t.KubernetesCA != pins.KubernetesCA ||
		full.Cluster.Trust.SystemUID != "" && t.SystemUID != "" && t.SystemUID != full.Cluster.Trust.SystemUID ||
		c.ValidateAccess() != nil || (full.Tunnel == nil) != (c.Tunnel == nil) {
		return false
	}
	for name, actual := range c.Machines {
		expected, ok := full.Machines[name]
		if !ok || !matchesMachine(name, expected, actual) {
			return false
		}
	}
	if c.Tunnel != nil {
		tunnel := *full.Tunnel
		tunnel.Peers = maps.Clone(full.Tunnel.Peers)
		for name := range tunnel.Peers {
			if _, keep := c.Machines[name]; !keep {
				delete(tunnel.Peers, name)
			}
		}
		if !reflect.DeepEqual(&tunnel, c.Tunnel) {
			return false
		}
	}
	c.Cluster.Trust, c.Machines, c.Tunnel = full.Cluster.Trust, full.Machines, full.Tunnel
	return reflect.DeepEqual(c, full)
}

func matchesMachine(name string, want, got intent.Machine) bool {
	if want.Role != got.Role || want.Address != got.Address ||
		want.Hostname != "" && want.Hostname != got.Hostname || want.Hostname == "" && got.Hostname != "" && got.Hostname != name ||
		want.Arch != "" && want.Arch != got.Arch || want.Firmware != "" && want.Firmware != got.Firmware ||
		want.Identity != (intent.Identity{}) && want.Identity != got.Identity {
		return false
	}
	a, b := want.Provisioning, got.Provisioning
	// Debian SSH options do not exist on an already authenticated Talos
	// guest. Preserve explicit hardware and provisioning pins for all other cases.
	if b == nil && got.ObservedLink != "" && want.NeedsDiscovery() && !got.NeedsDiscovery() {
		return true
	}
	if a == nil {
		return true
	}
	return b != nil && (a.User == "" || a.User == b.User) && (a.Port == 0 || a.Port == b.Port) &&
		(a.HostKey == "" || a.HostKey == b.HostKey) && (a.Link == "" || a.Link == b.Link) &&
		(a.AdminIPv4 == "" || a.AdminIPv4 == b.AdminIPv4)
}

// Client profiles combine the declared endpoint with credentials issued by
// the existing signers. Only the editor may put the result in Key resources.
func issueClients(ctx context.Context, c intent.Config, signers []byte, dst map[string][]byte) error {
	planes := c.ControlPlanes()
	if len(planes) != 1 || len(signers) == 0 {
		return errOwner
	}
	endpoint, err := netip.ParseAddr(c.ClientAddress(planes[0]))
	if err != nil || !endpoint.Is4() {
		return errOwner
	}
	_, tc, kc, err := talosconfig.InitialClients(ctx, talosconfig.Request{
		Name: c.Cluster.Name, TalosVersion: c.Cluster.Talos, KubernetesVersion: c.Cluster.Kubernetes,
		Role: "controlplane", Endpoint: endpoint, Secrets: signers,
	})
	if err != nil {
		return err
	}
	dst["talosconfig"], dst["kubeconfig"] = tc, kc
	return nil
}

// Intent proposes only declared topology and durable credentials. It neither
// inspects machines nor publishes files. The caller reviews and publishes the
// complete return value, then calls Verify against the resulting checkout.
func (s *Session) Intent(ctx context.Context, c intent.Config) (intent.Config, intent.KeySet, error) {
	if err := ctx.Err(); err != nil {
		return intent.Config{}, nil, err
	}
	if s == nil || s.desired == nil || s.box.recipient == nil || !s.matches(*s.desired) || !canDeclare(*s.desired, c, s.files["talosconfig"] == nil) {
		return intent.Config{}, nil, errDesired
	}
	if _, err := intent.Split(c); err != nil {
		return intent.Config{}, nil, err
	}
	if _, err := signerPins(s.files); err != nil {
		return intent.Config{}, nil, err
	}
	generated := map[string][]byte{}
	defer func() { wipe(generated) }()
	network, raw, err := assignTunnel(c, s.files)
	if err != nil {
		return intent.Config{}, nil, err
	}
	if raw != nil {
		generated[tunnelFile] = raw
	}
	c.Cluster.Trust = intent.Trust{}
	c.Tunnel = network
	if len(c.Machines) != 0 && s.files["talosconfig"] == nil {
		if err = issueClients(ctx, c, s.files["talos-secrets.yaml"], generated); err != nil {
			return intent.Config{}, nil, err
		}
	}
	candidate := maps.Clone(s.files)
	maps.Copy(candidate, generated)
	generated["authority.json"] = ownership(c, candidate["talosconfig"] != nil)
	candidate["authority.json"] = generated["authority.json"]
	snapshot, err := snapshotOf(c)
	if err != nil {
		return intent.Config{}, nil, err
	}
	if maps.EqualFunc(candidate, s.files, bytes.Equal) {
		return c, maps.Clone(s.ring), nil
	}
	box := s.box
	ring, err := sealed(c, &box, candidate)
	if err != nil {
		return intent.Config{}, nil, err
	}
	if err = ctx.Err(); err != nil {
		return intent.Config{}, nil, err
	}
	for name := range generated {
		clear(s.files[name])
	}
	s.box, s.files, s.desired, s.ring = box, candidate, snapshot, maps.Clone(ring)
	generated = nil
	return c, ring, nil
}

// The editor may add machines, but must preserve every existing declaration.
// A tunnel determines the client endpoints and must precede client issuance.
func canDeclare(before, next intent.Config, beforeClients bool) bool {
	for _, m := range next.Machines {
		if m.ObservedLink != "" {
			return false
		}
	}
	for name, original := range before.Machines {
		if !reflect.DeepEqual(original, next.Machines[name]) {
			return false
		}
	}
	next.Machines = before.Machines
	if beforeClients && before.Tunnel == nil {
		next.Tunnel = nil
	}
	return reflect.DeepEqual(before, next)
}

func (s *Session) installationMatches(c intent.Config) bool {
	return s.matches(c) && s.box.recipient != nil && c.ValidateCredentials() == nil && s.files["talos-secrets.yaml"] != nil &&
		((s.files["talosconfig"] != nil && s.files["kubeconfig"] != nil) ||
			(s.pending["talosconfig"] != nil && s.pending["kubeconfig"] != nil))
}

// MachineConfig renders only for a caller-verified in-memory installation
// target. The caller clears the result after transfer to Debian.
func (s *Session) MachineConfig(ctx context.Context, c intent.Config) ([]byte, error) {
	if !s.installationMatches(c) || c.Cluster.Trust.Pending != intent.Installing || c.Machines[c.InstallTarget()].Provisioning == nil {
		return nil, errDesired
	}
	key, err := s.tunnelKey(c, c.InstallTarget())
	if err != nil {
		return nil, err
	}
	defer clear(key)
	build := talosconfig.InstallationRequest
	if c.Cluster.Trust.Joining != "" {
		build = talosconfig.WorkerRequest
	}
	r, err := build(c, key)
	if err != nil {
		return nil, err
	}
	defer clear(r.NetworkPatch)
	r.Secrets = s.files["talos-secrets.yaml"]
	return talosconfig.Generate(ctx, r)
}
