package profile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"filippo.io/age"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/host"
	"github.com/theking90000/chomage/integrations/recovery"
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
	if s.temp != "" {
		host.Forget(filepath.Join(s.temp, "platform"))
		host.Forget(filepath.Join(s.temp, "publisher"))
	}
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
	return host.Seal(raw)
}

// Runtime exposes only the client pair and Git reader for this invocation.
func (s *Session) Runtime() (string, error) {
	return s.project("platform", "known_hosts", "git-reader", "kubeconfig", "talosconfig")
}

// Publisher supplies the CLI push identity only to explicit Git editing commands.
func (s *Session) Publisher() (string, error) {
	if !s.HasPublisher() {
		return "", errors.New("publication requires the Git writer and Flux reader")
	}
	return s.project("publisher", "known_hosts", "git-reader", "git-bootstrap")
}

// Scratch is a private directory scoped to the current session.
// Use a dedicated session when launching an interactive platform client.
func (s *Session) Scratch() (string, error) {
	if len(s.files) == 0 {
		return "", errors.New("closed credential session")
	}
	if s.temp == "" {
		base, err := host.ScratchBase()
		if err != nil {
			return "", err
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
	if runtime.GOOS == "darwin" {
		return s.memoryProfile(path, material)
	}
	if err := recovery.Install(path, material); err != nil {
		return "", err
	}
	return path, nil
}

// DeliveryKeys returns only the identities projected into the cluster.
// The CLI publisher stays in the master session.
func (s *Session) DeliveryKeys(c intent.Config) (reader, hosts, writer []byte, err error) {
	if !s.matches(c) || c.Validate() != nil {
		return nil, nil, nil, errDesired
	}
	return bytes.Clone(s.files["git-reader"]), bytes.Clone(s.files["known_hosts"]), bytes.Clone(s.files["git-writer"]), nil
}

func (s *Session) HasPublisher() bool {
	return s.files["git-bootstrap"] != nil && s.files["git-reader"] != nil && s.files["known_hosts"] != nil
}

// GitPublicKeys returns only deployable public keys. Machine access remains separate.
func (s *Session) GitPublicKeys() map[string]string {
	return map[string]string{
		"git-reader":    s.public["git-reader"],
		"git-bootstrap": s.public["git-bootstrap"],
		"git-writer":    s.public["git-writer"],
	}
}

func (s *Session) Hint(out io.Writer) {
	public := s.public
	for _, item := range []struct{ role, description string }{
		{"machine", "Debian · add this public key through the provider or authorized_keys"},
		{"git-reader", "Flux reader (git-reader) · grant read-only access to the private repository"},
		{"git-bootstrap", "Bootstrap publisher (git-bootstrap) · grant write access to this repository"},
		{"git-writer", "Cluster writer (git-writer) · grant write access only to enable in-cluster edits"},
	} {
		if key := public[item.role]; key != "" {
			fmt.Fprintf(out, "\n%s\n%s\n", item.description, key)
		}
	}
}

// OpenSSH needs a pinned host file and a public identity to select the
// corresponding agent key. Only these public values may reach local storage.
func (s *Session) memoryProfile(path string, material map[string][]byte) (string, error) {
	public := map[string][]byte{"known_hosts": material["known_hosts"]}
	for _, role := range []string{"git-reader", "git-bootstrap"} {
		if material[role] != nil {
			if s.public[role] == "" {
				return "", errors.New("missing public Git identity")
			}
			public[role] = []byte(s.public[role] + "\n")
		}
	}
	if err := recovery.Install(path, public); err != nil {
		return "", err
	}
	host.Register(path, material)
	return path, nil
}
