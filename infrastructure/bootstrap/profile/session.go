package profile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"filippo.io/age"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/internal/clients"
	"github.com/theking90000/chomage/integrations/recovery"
	"golang.org/x/sys/unix"
)

// Session lives for one bootstrap invocation. The checkout and one recovery
// secret are sufficient, regardless of earlier profiles with the same name.
type Session struct {
	master, operator *age.X25519Identity
	files, wire      map[string][]byte
	public           map[string]string
	desired          *intent.Config
	runtime          *intent.Config
	ring             intent.KeySet
	temp             string
}

func (s *Session) Close() {
	wipe(s.files)
	wipe(s.wire)
	if s.temp != "" {
		_ = os.RemoveAll(s.temp)
	}
	*s = Session{}
}

// OperatorIdentity is the only age secret passed to the cluster.
func (s *Session) OperatorIdentity() []byte { return []byte(s.operator.String()) }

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
	raw := s.files[name]
	if len(raw) == 0 {
		return nil, errors.New("platform client has not been issued")
	}
	return clients.Seal(raw)
}

// Runtime projects only the keys used by external clients into a private
// tmpfs for as long as needed. Machine SSH and all issuing keys stay in memory.
func (s *Session) Runtime() (string, error) {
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

func (s *Session) Hint(out io.Writer) {
	public := s.public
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
