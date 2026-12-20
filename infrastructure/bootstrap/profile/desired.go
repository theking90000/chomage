package profile

import (
	"context"
	"maps"
	"reflect"

	"filippo.io/age"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/recovery"
)

func readDesired(root string) (intent.Config, intent.KeySet, error) {
	docs, err := intent.ReadFiles(root)
	if err != nil {
		return intent.Config{}, nil, err
	}
	c, err := docs.Draft()
	if err != nil {
		return intent.Config{}, nil, err
	}
	keys, err := docs.Keys()
	if err != nil || keys == nil {
		return intent.Config{}, nil, errDesired
	}
	return c, keys, nil
}

func unlockMaster(ring intent.KeySet) (*age.X25519Identity, error) {
	pass, err := password(false)
	if err != nil {
		return nil, err
	}
	_, id, err := recovery.Passphrase(pass)
	clear(pass)
	if err != nil {
		return nil, err
	}
	return openIdentity(ring["master"], id)
}

func OpenDesired(ctx context.Context, root string, c intent.Config) (*Session, error) {
	current, ring, err := readDesired(root)
	if err != nil || !reflect.DeepEqual(current, c) {
		return nil, errDesired
	}
	master, err := unlockMaster(ring)
	if err != nil {
		return nil, err
	}
	s, err := unlock(current, ring, master)
	if err != nil {
		return nil, err
	}
	if err = s.Verify(root, c); err == nil {
		err = ctx.Err()
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Session) Verify(root string, c intent.Config) error {
	current, ring, err := readDesired(root)
	if err != nil || s.desired == nil || !reflect.DeepEqual(current, *s.desired) || !reflect.DeepEqual(current, c) || !maps.Equal(ring, s.ring) {
		return errDesired
	}
	return nil
}

// Validate a proposed transaction before showing the diff. The password
// recipient and both identities remain unchanged during resource creation.
func (s *Session) CheckProposal(files intent.Files, c intent.Config) error {
	ring, err := files.Keys()
	if err != nil {
		return err
	}
	for name, k := range s.ring {
		if ring[name] != k {
			return errDesired
		}
	}
	check, err := unlock(c, ring, s.master)
	if err != nil {
		return err
	}
	check.Close()
	return nil
}

// Issue temporary clients from the signers and the current private endpoint.
// No generated client, CA fingerprint or runtime projection is written to Git.
func (s *Session) Bootstrap(ctx context.Context) (intent.Config, error) {
	c, err := s.desired.Bootstrap(s.public, s.ring)
	if err != nil {
		return intent.Config{}, err
	}
	return s.clientsFor(ctx, c)
}

// SelectGateway reissues temporary profiles for a declared direct path.
// The TLS client checks the selected private IP against the same signers.
func (s *Session) SelectGateway(ctx context.Context, name string) (intent.Config, error) {
	if s.runtime == nil || !s.runtime.Tunnel.RecoveryEndpoint(name) || s.runtime.Machines[name].Role != "controlplane" {
		return intent.Config{}, errDesired
	}
	c := *s.runtime
	if c.Tunnel.Hub == name {
		return c, nil
	}
	t := *c.Tunnel
	t.DefaultEndpoint = t.Endpoint
	t.Hub, t.Endpoint = name, t.Members[c.NodeAddress(name)].Endpoint
	c.Tunnel = &t
	clear(s.files["talosconfig"])
	clear(s.files["kubeconfig"])
	return s.clientsFor(ctx, c)
}

func (s *Session) clientsFor(ctx context.Context, c intent.Config) (intent.Config, error) {
	if err := issueClients(ctx, &c, s.files["talos-secrets.yaml"], s.files); err != nil {
		return intent.Config{}, err
	}
	if err := observe.CheckProfiles(c, s.files["talosconfig"], s.files["kubeconfig"]); err != nil {
		return intent.Config{}, err
	}
	s.runtime = &c
	return c, nil
}

// GatewayProfiles prepares independent private client files so the watcher
// can change proxies without keeping the master identity or signers unlocked.
func (s *Session) GatewayProfiles(ctx context.Context, c intent.Config) (map[string]intent.Config, map[string]string, error) {
	configs := map[string]intent.Config{}
	dirs := map[string]string{}
	for _, name := range c.ControlPlanes() {
		if !c.Tunnel.RecoveryEndpoint(name) {
			continue
		}
		base := c
		t := *c.Tunnel
		t.DefaultEndpoint = t.Endpoint
		t.Hub, t.Endpoint = name, t.Members[c.NodeAddress(name)].Endpoint
		base.Tunnel = &t
		clear(s.files["talosconfig"])
		clear(s.files["kubeconfig"])
		base, err := s.clientsFor(ctx, base)
		if err != nil {
			return nil, nil, err
		}
		dir, err := s.project("gateway-"+name, "talosconfig", "kubeconfig", "known_hosts", "git-reader")
		if err != nil {
			return nil, nil, err
		}
		configs[name], dirs[name] = base, dir
	}
	wipe(s.files)
	wipe(s.wire)
	s.master, s.operator = nil, nil
	return configs, dirs, nil
}

// KubernetesClient opens the private API with the temporary operator profile.
func (s *Session) KubernetesClient(c intent.Config) (*observe.Kubernetes, error) {
	if !s.matches(c) {
		return nil, errDesired
	}
	return observe.NewKubernetes(s.files["kubeconfig"])
}

// UserConfig issues only a named, verified KubernetesAccess client. The
// caller supplies the observed UID and clears the exported file after use.
func (s *Session) UserConfig(ctx context.Context, c intent.Config, name, uid string) ([]byte, error) {
	if !s.matches(c) {
		return nil, errDesired
	}
	r, err := clientRequest(c, s.files["talos-secrets.yaml"])
	if err != nil {
		return nil, err
	}
	return talosconfig.UserConfig(ctx, r, name, uid, c.KubernetesAccess[name])
}
