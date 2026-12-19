package profile

import (
	"context"
	"maps"
	"reflect"
	"time"

	"github.com/theking90000/chomage/configuration/intent"
)

// OpenDesired authenticates the exact checkout. No credentials are generated
// or projected by an unlock, including when a client has expired.
func OpenDesired(ctx context.Context, root string, c intent.Config) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	current, ring, err := readDesired(root)
	if err != nil || !reflect.DeepEqual(current, c) {
		return nil, errDesired
	}
	box, files, err := openKeySet(root, current, "", false, ring)
	if err != nil {
		return nil, err
	}
	s := &Session{box: box, files: files, cluster: current.Cluster.Name, desired: &current, ring: ring}
	if err = archivedAccess(current, files); err == nil {
		// Unlocking can block for a password. Do not retain a stale snapshot.
		_, err = s.currentRing(root)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func snapshotOf(c intent.Config) (*intent.Config, error) {
	docs, err := intent.Split(c)
	if err != nil {
		return nil, err
	}
	frozen, err := docs.Draft()
	if err != nil {
		return nil, err
	}
	return &frozen, nil
}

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

func (s *Session) currentRing(root string) (intent.KeySet, error) {
	if s.desired == nil {
		return readKeys(root)
	}
	c, keys, err := readDesired(root)
	if err != nil || !reflect.DeepEqual(c, *s.desired) || !maps.Equal(s.ring, keys) {
		return nil, errDesired
	}
	return keys, nil
}

// Preserve authenticated original clients, even after expiry. Only their
// current or historical validity is checked here. A legacy imported profile
// can have a narrower role and no authority to issue new certificates.
func archivedAccess(c intent.Config, files map[string][]byte) error {
	if files["talosconfig"] == nil && files["kubeconfig"] == nil {
		if c.Cluster.Trust != (intent.Trust{}) || files["talos-secrets.yaml"] == nil {
			return errOwner
		}
		return nil
	}
	access, err := accessConfig(c, files)
	if err != nil {
		return err
	}
	if c.Cluster.Trust.SystemUID != "" && c.Cluster.Trust.Pending == "" && validateClients(c, files) == nil {
		return nil
	}
	_, _, err = checkedPair(access, files, time.Now())
	return err
}

// Pins returns only the fingerprints of the authenticated signing pairs.
// No UID, phase, or hardware observations are imported from the checkout.
func (s *Session) Pins(c intent.Config) (intent.Trust, error) {
	if !s.matches(c) {
		return intent.Trust{}, errOwner
	}
	full := s.inventory(c)
	if err := archivedAccess(full, s.files); err != nil {
		return intent.Trust{}, err
	}
	pins, err := signerPins(s.files)
	if err != nil || full.Cluster.Trust != (intent.Trust{}) &&
		(pins.TalosCA != full.Cluster.Trust.TalosCA || pins.KubernetesCA != full.Cluster.Trust.KubernetesCA) {
		return intent.Trust{}, errOwner
	}
	return pins, nil
}

// Only actual client use may mint an ephemeral replacement. Keep the
// originally authenticated bytes for Verify and every future proposal.
func (s *Session) activeClients() error {
	if s.desired == nil || len(s.desired.Machines) == 0 {
		return nil
	}
	c, err := accessConfig(*s.desired, s.files)
	if err != nil {
		return err
	}
	// A hand-written first Machine can use the signers from init directly.
	// An incomplete or tampered archive is rejected during OpenDesired.
	if s.files["talosconfig"] == nil && s.files["kubeconfig"] == nil && s.pending == nil {
		pair := map[string][]byte{}
		if err := issueClients(context.Background(), c, s.files["talos-secrets.yaml"], pair); err != nil {
			return err
		}
		s.pending = pair
	}
	active := maps.Clone(s.files)
	maps.Copy(active, s.pending)
	if err = validateClients(c, active); err == nil || s.files["talosconfig"] == nil {
		return err
	}
	replacements := map[string][]byte{}
	if _, err := stageClients(context.Background(), c, s.files, replacements, func(Reissued) bool { return true }); err != nil {
		wipe(replacements)
		return err
	}
	wipe(s.pending)
	s.pending = replacements
	return nil
}
