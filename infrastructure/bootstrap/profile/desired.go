package profile

import (
	"context"
	"maps"
	"reflect"

	"filippo.io/age"

	"github.com/theking90000/chomage/configuration/intent"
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
	if err = issueClients(ctx, &c, s.files["talos-secrets.yaml"], s.files); err != nil {
		return intent.Config{}, err
	}
	if err = observe.CheckProfiles(c, s.files["talosconfig"], s.files["kubeconfig"]); err != nil {
		return intent.Config{}, err
	}
	s.runtime = &c
	return c, nil
}
