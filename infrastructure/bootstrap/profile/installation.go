package profile

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"net/netip"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
)

var errCheckpoint = errors.New("installation checkpoint differs from the verified Keyring or is out of order")

// MachineSSH returns a temporary copy for Debian enrollment only. The caller
// clears it on return. No default SSH agent or workstation file participates.
func (s *Session) MachineSSH() []byte {
	return bytes.Clone(s.files["ssh"])
}

func (s *Session) matches(c intent.Config) bool {
	return s.matchesAuthority(c) && checkTunnel(c, s.files) == nil
}

func (s *Session) matchesAuthority(c intent.Config) bool {
	return s != nil && s.cluster == c.Cluster.Name && bytes.Equal(s.files["authority.json"], authority(c))
}

// Prepare creates a new authority only for the first enrolled control plane.
// Reject any existing platform material, including partial imports. Nothing
// changes on disk. The caller must publish the returned Keyring and public
// configuration together before attempting a remote operation.
func (s *Session) Prepare(ctx context.Context, c intent.Config) (intent.Config, intent.Keyring, error) {
	if !s.matches(c) || c.Cluster.Trust != (intent.Trust{}) || c.GitOps == nil ||
		len(c.Enrolled().Machines) != 1 || len(c.Retired) != 0 || s.files["talos-secrets.yaml"] != nil ||
		s.files["talosconfig"] != nil || s.files["kubeconfig"] != nil {
		return intent.Config{}, intent.Keyring{}, errCheckpoint
	}
	target := c.InstallTarget()
	m := c.Machines[target]
	if m.Provisioning == nil || m.Hostname == "" || m.Role != "controlplane" {
		return intent.Config{}, intent.Keyring{}, errCheckpoint
	}
	if err := ctx.Err(); err != nil {
		return intent.Config{}, intent.Keyring{}, err
	}

	// Assign the hub before issuing either client. A portable operator's
	// TLS endpoint is the hub's private address from the first checkpoint.
	generated := map[string][]byte{}
	defer func() { wipe(generated) }()
	if c.Tunnel != nil {
		tunnel, keyFile, err := enrollHub(c)
		if err != nil {
			return intent.Config{}, intent.Keyring{}, err
		}
		c.Tunnel = tunnel
		generated[tunnelFile] = keyFile
	}
	endpoint, err := netip.ParseAddr(c.ClientAddress(target))
	if err != nil || !endpoint.Is4() {
		return intent.Config{}, intent.Keyring{}, errCheckpoint
	}
	export, err := talosconfig.NewSecrets(ctx, c.Cluster.Talos)
	if err != nil {
		return intent.Config{}, intent.Keyring{}, err
	}
	generated["talos-secrets.yaml"] = export
	trust, tc, kc, err := talosconfig.InitialClients(ctx, talosconfig.Request{
		Name: c.Cluster.Name, TalosVersion: c.Cluster.Talos, KubernetesVersion: c.Cluster.Kubernetes,
		Role: m.Role, Endpoint: endpoint, Secrets: export,
	})
	if err != nil {
		return intent.Config{}, intent.Keyring{}, err
	}
	generated["talosconfig"], generated["kubeconfig"] = tc, kc
	trust.Pending = intent.Prepared
	c.Cluster.Trust = trust
	candidate := maps.Clone(s.files)
	maps.Copy(candidate, generated)

	// Exercise the actual native generator before taking Debian offline.
	cfg, err := machineConfig(ctx, c, candidate)
	clear(cfg)
	if err != nil {
		return intent.Config{}, intent.Keyring{}, err
	}
	ring, err := s.replace(c, candidate)
	if err != nil {
		return intent.Config{}, intent.Keyring{}, err
	}
	generated = nil // The session now owns the generated material.
	return c, ring, nil
}

// PrepareWorker retains the bound authority. The caller has authenticated
// Debian and confirmed the public egress. A failed trial generation must
// leave both the old session and the input declaration usable for retry.
func (s *Session) PrepareWorker(ctx context.Context, c intent.Config, actual intent.Machine, source string) (intent.Config, intent.Keyring, error) {
	name := c.InstallTarget()
	if c.Tunnel == nil || c.Cluster.Trust.Pending != "" || !intent.UUID(c.Cluster.Trust.SystemUID) ||
		!s.HasPublisher() || !s.installationMatches(c) || !c.Machines[name].MatchesDiscovery(name, actual) || actual.Role != "worker" {
		return intent.Config{}, intent.Keyring{}, errCheckpoint
	}
	keys, err := tunnelKeys(c, s.files)
	if err != nil {
		return intent.Config{}, intent.Keyring{}, err
	}
	defer wipe(keys)
	tunnel, keyFile, err := addPeer(c.Tunnel, name, actual.Identity.UUID, source, keys)
	if err != nil {
		return intent.Config{}, intent.Keyring{}, err
	}
	c.Machines = maps.Clone(c.Machines)
	c.Machines[name] = actual
	c.Tunnel = tunnel
	c.Cluster.Trust.Joining, c.Cluster.Trust.Pending = name, intent.Prepared
	candidate := maps.Clone(s.files)
	old := candidate[tunnelFile]
	candidate[tunnelFile] = keyFile
	raw, err := machineConfig(ctx, c, candidate)
	clear(raw)
	if err == nil {
		var ring intent.Keyring
		ring, err = s.replace(c, candidate)
		if err == nil {
			clear(old)
			return c, ring, nil
		}
	}
	clear(keyFile)
	return intent.Config{}, intent.Keyring{}, err
}

func (s *Session) installationMatches(c intent.Config) bool {
	return s.box.recipient != nil && s.matches(c) && c.ValidateCredentials() == nil && s.files["talos-secrets.yaml"] != nil &&
		s.files["talosconfig"] != nil && s.files["kubeconfig"] != nil
}

// RenewBoot reseals the same authority with fresh randomness. As with other
// installation checkpoints this includes any approved replacement clients.
// The reservation does not authorize any machine operation.
func (s *Session) RenewBoot(c intent.Config) (intent.Keyring, error) {
	if c.Cluster.Trust.Pending != intent.Booting ||
		!s.HasPublisher() || !s.installationMatches(c) {
		return intent.Keyring{}, errCheckpoint
	}
	return s.replace(c, maps.Clone(s.files))
}

// Advance consumes the current authenticated phase. The system UID can only
// be supplied by the caller after a verified Kubernetes readiness observation.
func (s *Session) Advance(c intent.Config, phase, uid string) (intent.Config, intent.Keyring, error) {
	if !s.installationMatches(c) {
		return intent.Config{}, intent.Keyring{}, errCheckpoint
	}
	before := c.Cluster.Trust
	t := &c.Cluster.Trust
	t.Pending = phase
	if phase == "" {
		t.SystemUID, t.Joining = uid, ""
	} else if uid != "" {
		return intent.Config{}, intent.Keyring{}, errCheckpoint
	}
	if !before.CanAdvance(*t) {
		return intent.Config{}, intent.Keyring{}, errCheckpoint
	}
	ring, err := s.replace(c, maps.Clone(s.files))
	if err != nil {
		return intent.Config{}, intent.Keyring{}, err
	}
	return c, ring, nil
}

func (s *Session) replace(c intent.Config, candidate map[string][]byte) (intent.Keyring, error) {
	candidate["authority.json"] = authority(c)
	maps.Copy(candidate, s.pending)
	ring, err := sealed(c, s.box, candidate)
	if err != nil {
		return intent.Keyring{}, err
	}
	for name := range s.pending {
		clear(s.files[name])
	}
	s.pending = nil
	clear(s.files["authority.json"])
	s.files = candidate
	if s.checkpoint != nil {
		s.checkpoint = &ring
	}
	return ring, nil
}

// MachineConfig returns fresh, strictly validated bytes bound to the exact
// enrollment. The caller clears the result after passing it to maintenance.
func (s *Session) MachineConfig(ctx context.Context, c intent.Config) ([]byte, error) {
	if !s.matches(c) || c.Cluster.Trust.Pending != intent.Booting {
		return nil, errCheckpoint
	}
	return machineConfig(ctx, c, s.files)
}

func machineConfig(ctx context.Context, c intent.Config, files map[string][]byte) ([]byte, error) {
	keys, err := tunnelKeys(c, files)
	if err != nil {
		return nil, err
	}
	defer wipe(keys)
	var key []byte
	if c.Tunnel != nil {
		key = keys[c.Machines[c.InstallTarget()].Identity.UUID]
	}
	build := talosconfig.InstallationRequest
	if c.Cluster.Trust.Joining != "" {
		build = talosconfig.WorkerRequest
	}
	r, err := build(c, key)
	if err != nil {
		return nil, err
	}
	defer clear(r.NetworkPatch)
	r.Secrets = files["talos-secrets.yaml"]
	return talosconfig.Generate(ctx, r)
}
