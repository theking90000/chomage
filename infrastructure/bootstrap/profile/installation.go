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

func (s *Session) matches(c intent.Config) bool {
	return s != nil && s.runtime != nil && s.runtimeSubset(*s.runtime, c)
}

// A runtime projection can resolve unknown hardware and omit waiting
// workers. It cannot change a reviewed constraint, endpoint or key.
func (s *Session) runtimeSubset(full, c intent.Config) bool {
	pins := full.Cluster.Trust
	t := c.Cluster.Trust
	if t.TalosCA != pins.TalosCA || t.KubernetesCA != pins.KubernetesCA ||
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
// the existing signers. These profiles live only for this invocation.
func issueClients(ctx context.Context, c *intent.Config, signers []byte, dst map[string][]byte) error {
	planes := c.ControlPlanes()
	if len(planes) != 1 || len(signers) == 0 {
		return errOwner
	}
	endpoint, err := netip.ParseAddr(c.ClientAddress(planes[0]))
	if err != nil || !endpoint.Is4() {
		return errOwner
	}
	pins, tc, kc, err := talosconfig.InitialClients(ctx, talosconfig.Request{
		Name: c.Cluster.Name, TalosVersion: c.Cluster.Talos, KubernetesVersion: c.Cluster.Kubernetes,
		Role: "controlplane", Endpoint: endpoint, Secrets: signers,
	})
	if err != nil {
		return err
	}
	c.Cluster.Trust = pins
	dst["talosconfig"], dst["kubeconfig"] = tc, kc
	return nil
}

func (s *Session) installationMatches(c intent.Config) bool {
	return s.matches(c) && c.ValidateCredentials() == nil && s.files["talosconfig"] != nil && s.files["kubeconfig"] != nil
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
	if err := r.AttachNetworks(c, c.InstallTarget(), s.wire); err != nil {
		return nil, err
	}
	r.Secrets = s.files["talos-secrets.yaml"]
	return talosconfig.Generate(ctx, r)
}
