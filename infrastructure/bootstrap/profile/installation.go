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
	return s.cluster == c.Cluster.Name && bytes.Equal(s.files["authority.json"], authority(c)) && checkTunnel(c, s.files) == nil
}

// Prepare creates a new authority only for the first enrolled control plane.
// Reject any existing platform material, including partial imports. Nothing
// changes on disk. The caller must publish the returned Keyring and public
// configuration together before attempting a remote operation.
func (s *Session) Prepare(ctx context.Context, c intent.Config) (intent.Config, intent.Keyring, error) {
	if !s.matches(c) || c.Cluster.Trust != (intent.Trust{}) || c.GitOps == nil ||
		len(c.Machines) != 1 || len(c.Retired) != 0 || s.files["talos-secrets.yaml"] != nil ||
		s.files["talosconfig"] != nil || s.files["kubeconfig"] != nil {
		return intent.Config{}, intent.Keyring{}, errCheckpoint
	}
	m := c.Machines[c.Names()[0]]
	endpoint, err := netip.ParseAddr(m.Address)
	if err != nil || !endpoint.Is4() || m.Provisioning == nil || m.Hostname == "" || m.Role != "controlplane" {
		return intent.Config{}, intent.Keyring{}, errCheckpoint
	}
	export, err := talosconfig.NewSecrets(ctx, c.Cluster.Talos)
	if err != nil {
		return intent.Config{}, intent.Keyring{}, err
	}
	trust, tc, kc, err := talosconfig.InitialClients(ctx, talosconfig.Request{
		Name: c.Cluster.Name, TalosVersion: c.Cluster.Talos, KubernetesVersion: c.Cluster.Kubernetes,
		Role: m.Role, Endpoint: endpoint, Secrets: export,
	})
	if err != nil {
		clear(export)
		return intent.Config{}, intent.Keyring{}, err
	}
	candidate := maps.Clone(s.files)
	if c.Tunnel != nil {
		tunnel, keyFile, e := enrollHub(c)
		if e != nil {
			clear(export)
			clear(tc)
			clear(kc)
			return intent.Config{}, intent.Keyring{}, e
		}
		c.Tunnel = tunnel
		candidate[tunnelFile] = keyFile
	}
	trust.Pending = intent.Prepared
	c.Cluster.Trust = trust
	candidate["talos-secrets.yaml"], candidate["talosconfig"], candidate["kubeconfig"] = export, tc, kc

	// Exercise the actual native generator before taking Debian offline.
	cfg, err := machineConfig(ctx, c, candidate)
	clear(cfg)
	if err == nil {
		var ring intent.Keyring
		ring, err = s.replace(c, candidate)
		if err == nil {
			return c, ring, nil
		}
	}
	clear(export)
	clear(tc)
	clear(kc)
	clear(candidate[tunnelFile])
	return intent.Config{}, intent.Keyring{}, err
}

func (s *Session) installationMatches(c intent.Config) bool {
	return s.matches(c) && c.ValidateCredentials() == nil && s.files["talos-secrets.yaml"] != nil &&
		s.files["talosconfig"] != nil && s.files["kubeconfig"] != nil
}

// RenewBoot reseals the same authenticated authority and credentials with
// fresh randomness. This permits a distinct Git reservation for one RAM
// handoff without reversing trust or authorizing any machine operation.
func (s *Session) RenewBoot(c intent.Config) (intent.Keyring, error) {
	if c.Cluster.Trust.Pending != intent.Booting || c.Cluster.Trust.SystemUID != "" ||
		!s.HasPublisher() || !s.installationMatches(c) {
		return intent.Keyring{}, errCheckpoint
	}
	return sealed(c, s.box, s.files)
}

// Advance consumes the current authenticated phase. The system UID can only
// be supplied by the caller after a verified Kubernetes readiness observation.
func (s *Session) Advance(c intent.Config, phase, uid string) (intent.Config, intent.Keyring, error) {
	if !s.installationMatches(c) {
		return intent.Config{}, intent.Keyring{}, errCheckpoint
	}
	t := &c.Cluster.Trust
	switch t.Pending {
	case intent.Prepared:
		if phase != intent.Booting {
			return intent.Config{}, intent.Keyring{}, errCheckpoint
		}
	case intent.Booting:
		if phase != intent.Installing {
			return intent.Config{}, intent.Keyring{}, errCheckpoint
		}
	case intent.Installing:
		if phase != intent.StartingEtcd {
			return intent.Config{}, intent.Keyring{}, errCheckpoint
		}
	case intent.StartingEtcd:
		if phase != "" || !intent.UUID(uid) {
			return intent.Config{}, intent.Keyring{}, errCheckpoint
		}
	default:
		return intent.Config{}, intent.Keyring{}, errCheckpoint
	}
	if phase != "" && uid != "" {
		return intent.Config{}, intent.Keyring{}, errCheckpoint
	}
	t.Pending, t.SystemUID = phase, uid
	ring, err := s.replace(c, maps.Clone(s.files))
	if err != nil {
		return intent.Config{}, intent.Keyring{}, err
	}
	return c, ring, nil
}

func (s *Session) replace(c intent.Config, candidate map[string][]byte) (intent.Keyring, error) {
	candidate["authority.json"] = authority(c)
	ring, err := sealed(c, s.box, candidate)
	if err != nil {
		return intent.Keyring{}, err
	}
	clear(s.files["authority.json"])
	s.files = candidate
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
		key = keys[c.Machines[c.Tunnel.Hub].Identity.UUID]
	}
	r, err := talosconfig.InstallationRequest(c, key)
	if err != nil {
		return nil, err
	}
	defer clear(r.NetworkPatch)
	r.Secrets = files["talos-secrets.yaml"]
	return talosconfig.Generate(ctx, r)
}
