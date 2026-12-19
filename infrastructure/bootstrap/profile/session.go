package profile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/talosconfig"
	"github.com/theking90000/chomage/infrastructure/internal/clients"
	"github.com/theking90000/chomage/integrations/recovery"
	"golang.org/x/sys/unix"
)

// Session lives for one bootstrap invocation. The checkout and one recovery
// secret are sufficient, regardless of earlier profiles with the same name.
type Session struct {
	box     lockbox
	files   map[string][]byte
	cluster string
	temp    string
	desired *intent.Config
	ring    intent.KeySet
	// Replacements are for the current process only and never enter Git.
	pending map[string][]byte
}

// New generates a fresh set of roles in memory. In particular a password-based
// instance never reads or writes a workstation configuration directory.
func New(ctx context.Context, root string, c intent.Config, mode string, auth InitialKeys) (*Session, intent.KeySet, error) {
	if ctx.Err() != nil || !intent.Name(c.Cluster.Name) || c.Cluster.Trust != (intent.Trust{}) {
		return nil, nil, errors.New("expected a fresh instance")
	}
	box, err := keys(root, c.Cluster.Name, mode, true)
	if err != nil {
		return nil, nil, err
	}
	s := &Session{box: box, files: map[string][]byte{}, cluster: c.Cluster.Name}
	if err = populate(c, s.files, auth); err != nil {
		s.Close()
		return nil, nil, err
	}
	// The cluster owns its signers before any machine exists. Only the
	// endpoint-specific clients depend on enrollment.
	s.files["talos-secrets.yaml"], err = talosconfig.NewSecrets(ctx, c.Cluster.Talos)
	if err != nil {
		s.Close()
		return nil, nil, err
	}
	ring, err := sealed(c, &s.box, s.files)
	if err != nil {
		s.Close()
		return nil, nil, err
	}
	s.desired, err = snapshotOf(c)
	if err != nil {
		s.Close()
		return nil, nil, err
	}
	s.ring = maps.Clone(ring)
	return s, ring, nil
}

func Open(root string, c intent.Config) (*Session, error) {
	k, files, err := unlock(root, c, "", false)
	if err != nil {
		return nil, err
	}
	return &Session{box: k, files: files, cluster: c.Cluster.Name}, nil
}

// Verify reopens the current ciphertext using this session's recovery secret.
// Use it after taking the checkout lock and before acting on the proposal.
func (s *Session) Verify(root string, c intent.Config) error {
	if !s.matches(c) {
		return errDesired
	}
	ring, err := s.currentRing(root)
	if err != nil || ring == nil {
		return errDesired
	}
	opened, _, err := openKeys(c.Cluster.Name, ring, s.box.identity)
	defer wipe(opened)
	if err != nil || !maps.EqualFunc(s.files, opened, bytes.Equal) {
		return errDesired
	}
	return nil
}

func (s *Session) Close() {
	if s == nil {
		return
	}
	wipe(s.files)
	wipe(s.pending)
	s.files = nil
	s.pending = nil
	s.desired, s.ring = nil, nil
	s.box = lockbox{}
	if s.temp != "" {
		_ = os.RemoveAll(s.temp)
		s.temp = ""
	}
}

// ClientFile passes only the selected client profile to a native tool.
// No Git, machine or signer identity is projected into the child's home.
func (s *Session) ClientFile(c intent.Config, tool string) (*os.File, error) {
	if !s.matches(c) {
		return nil, errDesired
	}
	var name string
	switch tool {
	case "kubectl":
		name = "kubeconfig"
	case "talosctl":
		name = "talosconfig"
	default:
		return nil, errors.New("unknown platform client")
	}
	if err := s.activeClients(); err != nil {
		return nil, err
	}
	raw := s.files[name]
	if s.pending[name] != nil {
		raw = s.pending[name]
	}
	if len(raw) == 0 {
		return nil, errors.New("platform client has not been issued")
	}
	return clients.Seal(raw)
}

// Runtime projects only the keys used by external clients into a private
// tmpfs for as long as needed. Machine SSH and all issuing keys stay in memory.
func (s *Session) Runtime() (string, error) {
	if err := s.activeClients(); err != nil {
		return "", err
	}
	return s.project("platform", "known_hosts", "flux", "kubeconfig", "talosconfig")
}

// Publisher exposes the instance writer only to explicit Git editing commands.
func (s *Session) Publisher() (string, error) {
	if !s.HasPublisher() {
		return "", errors.New("publication requires the Git writer and Flux reader")
	}
	return s.project("publisher", "known_hosts", "flux", "git-writer")
}

// Publication is restricted to the first push. It projects the optional
// dashboard writer for a receive-pack probe without exposing platform clients.
func (s *Session) Publication() (string, error) {
	if !s.HasPublisher() || s.files["talosconfig"] != nil {
		return "", errors.New("initial publication requires the original Git identities")
	}
	return s.project("first-push", "known_hosts", "flux", "git-writer", "dashboard-writer")
}

// Scratch is a private tmpfs directory scoped to the current session.
// Use a dedicated session when launching an interactive platform client.
func (s *Session) Scratch() (string, error) {
	if len(s.files) == 0 {
		return "", errors.New("closed credential session")
	}
	if s.temp == "" {
		var fs unix.Statfs_t
		const base = "/dev/shm"
		if unix.Statfs(base, &fs) != nil || fs.Type != unix.TMPFS_MAGIC {
			return "", errors.New("a private temporary profile requires tmpfs at /dev/shm")
		}
		tmp, err := os.MkdirTemp(base, "chomage-")
		if err != nil {
			return "", errors.New("temporary profile unavailable")
		}
		s.temp = tmp
	}
	return s.temp, nil
}

func (s *Session) project(dir string, names ...string) (string, error) {
	if _, err := s.Scratch(); err != nil {
		return "", err
	}
	material := map[string][]byte{}
	for _, name := range names {
		b := s.files[name]
		if next := s.pending[name]; next != nil {
			b = next
		}
		if len(b) > 0 {
			material[name] = b
		}
	}
	path := filepath.Join(s.temp, dir)
	if err := recovery.Install(path, material); err != nil {
		return "", err
	}
	return path, nil
}

// RepositoryWriter returns only the separate dashboard key, only for the
// matching bound instance and an explicit request for edit access. The caller
// clears the copy. Never fall back to the bootstrap publisher.
func (s *Session) RepositoryWriter(c intent.Config) ([]byte, error) {
	_, app, ok := c.RepositoryClient()
	if !ok || app.Repository.Access != "write" {
		return nil, nil
	}
	if s == nil || !s.matches(c) || c.Validate() != nil || len(s.files["dashboard-writer"]) == 0 {
		return nil, errors.New("no verified writer key is available for this repository application")
	}
	return bytes.Clone(s.files["dashboard-writer"]), nil
}

func (s *Session) HasPublisher() bool {
	return s.files["git-writer"] != nil && s.files["flux"] != nil && s.files["known_hosts"] != nil
}

func (s *Session) Hint(out io.Writer, mode string) {
	if mode == "key" {
		if p, e := keyPath(s.cluster); e == nil {
			fmt.Fprintf(out, "Keep an independent copy of the recovery key at %s\n", p)
		}
	}
	public, err := publicInfo(s.files)
	if err != nil {
		return
	}
	for _, item := range []struct{ role, description string }{
		{"machine", "Debian · add this public key through the provider or authorized_keys"},
		{"flux", "Flux reader · grant read-only access to the private repository"},
		{"publisher", "Bootstrap publisher · grant write access to this repository"},
		{"dashboard", "Dashboard writer · grant write access only when enabling web edits"},
	} {
		if key := public[item.role]; key != "" {
			fmt.Fprintf(out, "\n%s\n%s\n", item.description, key)
		}
	}
}
