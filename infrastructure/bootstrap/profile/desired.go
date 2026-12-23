package profile

import (
	"context"
	"filippo.io/age"
	"maps"
	"reflect"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/recovery"
)

func readDesired(root string) (instance.Config, coreapi.KeySet, error) {
	docs, err := resources.ReadFiles(root)
	if err != nil {
		return instance.Config{}, nil, err
	}
	c, err := instance.Draft(docs)
	if err != nil {
		return instance.Config{}, nil, err
	}
	keys, err := instance.Keys(docs)
	if err != nil || keys == nil {
		return instance.Config{}, nil, errDesired
	}
	return c, keys, nil
}

func unlockMaster(ring coreapi.KeySet) (*age.X25519Identity, error) {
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

func OpenDesired(ctx context.Context, root string, c instance.Config) (*Session, error) {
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

func (s *Session) Verify(root string, c instance.Config) error {
	current, ring, err := readDesired(root)
	if err != nil || s.desired == nil || !reflect.DeepEqual(current, *s.desired) || !reflect.DeepEqual(current, c) || !maps.Equal(ring, s.ring) {
		return errDesired
	}
	return nil
}

// Existing Keys are immutable except for the exact opaque rotation
// requested at the terminal. Verify all credentials before showing the diff.
func (s *Session) CheckProposal(files resources.Files, c instance.Config, rotation *resources.Resource[coreapi.Key]) error {
	ring, err := instance.Keys(files)
	if err != nil {
		return err
	}
	for name, k := range s.ring {
		if ring[name] == k {
			continue
		}
		if rotation == nil || name != rotation.Metadata.Name || k.Type != "opaque" || ring[name].Type != "opaque" || ring[name] != rotation.Spec {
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
func (s *Session) Bootstrap(ctx context.Context) (instance.Config, error) {
	c, err := s.desired.Bootstrap(s.public, s.ring)
	if err != nil {
		return instance.Config{}, err
	}
	return s.clientsFor(ctx, c)
}

// SelectGateway reissues temporary profiles for a declared direct path.
// The TLS client checks the selected private IP against the same signers.
func (s *Session) SelectGateway(ctx context.Context, name string) (instance.Config, error) {
	if s.runtime == nil || !s.runtime.Tunnel.RecoveryEndpoint(name) || s.runtime.Machines[name].Role != "controlplane" {
		return instance.Config{}, errDesired
	}
	c := *s.runtime
	if c.Tunnel.Hub == name {
		return c, nil
	}
	t := *c.Tunnel
	t.DefaultEndpoint = t.Endpoint
	t.Hub, t.Endpoint = name, t.Members[c.NodeAddress(name)].Endpoint
	c.Tunnel = &t
	return s.clientsFor(ctx, c)
}

func (s *Session) clientsFor(ctx context.Context, c instance.Config) (instance.Config, error) {
	pair, err := s.issueClients(ctx, &c)
	if err != nil {
		return instance.Config{}, err
	}
	s.pair.Clear()
	s.pair = pair
	s.runtime = &c
	return c, nil
}

// GatewayProfiles retains independent client pairs so the watcher
// can change proxies without keeping the master identity or signers unlocked.
func (s *Session) GatewayProfiles(ctx context.Context, c instance.Config) (map[string]instance.Config, map[string]*observe.Profiles, error) {
	configs := map[string]instance.Config{}
	s.gateways = make(map[string]*observe.Profiles)
	for _, name := range c.ControlPlanes() {
		if !c.Tunnel.RecoveryEndpoint(name) {
			continue
		}
		base := c
		t := *c.Tunnel
		t.DefaultEndpoint = t.Endpoint
		t.Hub, t.Endpoint = name, t.Members[c.NodeAddress(name)].Endpoint
		base.Tunnel = &t
		pair, err := s.issueClients(ctx, &base)
		if err != nil {
			return nil, nil, err
		}
		configs[name], s.gateways[name] = base, pair
	}
	s.pair.Clear()
	s.pair, s.runtime = nil, nil
	reader := s.files["git-reader"]
	delete(s.files, "git-reader")
	wipe(s.files)
	s.files = map[string][]byte{"git-reader": reader}
	wipe(s.wire)
	s.master, s.operator = nil, nil
	return configs, s.gateways, nil
}

// KubernetesClient opens the private API with the temporary operator profile.
func (s *Session) KubernetesClient(c instance.Config) (*observe.Kubernetes, error) {
	if !s.matches(c) {
		return nil, errDesired
	}
	return observe.NewKubernetes(s.pair.Kubernetes)
}

// UserConfig issues only a named, verified KubernetesAccess client. The
// caller supplies the observed UID and clears the exported file after use.
func (s *Session) UserConfig(ctx context.Context, c instance.Config, name, uid string) ([]byte, error) {
	if !s.matches(c) {
		return nil, errDesired
	}
	r, err := clientRequest(c, s.files["talos-secrets.yaml"])
	if err != nil {
		return nil, err
	}
	return talosconfig.UserConfig(ctx, r, name, uid, c.KubernetesAccess[name])
}
