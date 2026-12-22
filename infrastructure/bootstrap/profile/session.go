package profile

import (
	"bytes"
	"errors"
	"filippo.io/age"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/gitaccess"
	"github.com/theking90000/chomage/integrations/host"
	"github.com/theking90000/chomage/integrations/recovery"
)

// Session lives for one bootstrap invocation. The checkout and one recovery
// secret are sufficient, regardless of earlier profiles with the same name.
type Session struct {
	master, operator *age.X25519Identity
	files, wire      map[string][]byte
	public           map[string]string
	desired          *instance.Config
	runtime          *instance.Config
	ring             coreapi.KeySet
	temp             string
	pair             *observe.Profiles
	gateways         map[string]*observe.Profiles
}

func (s *Session) Close() {
	s.pair.Clear()
	for _, pair := range s.gateways {
		pair.Clear()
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
func (s *Session) ClientFile(c instance.Config, tool string) (*os.File, error) {
	if !s.matches(c) {
		return nil, errDesired
	}
	var raw []byte
	switch tool {
	case "kubectl":
		raw = s.pair.Kubernetes
	case "talosctl":
		raw = s.pair.Talos
	default:
		return nil, errors.New("unknown platform client")
	}
	if len(raw) == 0 {
		return nil, errors.New("platform client has not been issued")
	}
	return host.CredentialPipe(raw)
}

// Clients borrows the current gateway's profiles for this invocation.
func (s *Session) Clients() *observe.Profiles {
	return s.pair
}

func (s *Session) Reader() (gitaccess.Profile, error) { return s.gitProfile(false) }

// Publisher supplies the CLI push identity only to explicit Git editing commands.
func (s *Session) Publisher() (gitaccess.Profile, error) { return s.gitProfile(true) }

// Only public host and identity files go to OpenSSH. The signing key for
// each command stays in memory and is cleared by Session.Close.
func (s *Session) gitProfile(publish bool) (gitaccess.Profile, error) {
	base, err := s.Scratch()
	if err != nil {
		return gitaccess.Profile{}, err
	}
	p := gitaccess.Profile{Dir: filepath.Join(base, "read"), Reader: s.files["git-reader"]}
	if len(p.Reader) == 0 || s.public["git-reader"] == "" {
		return gitaccess.Profile{}, errors.New("missing Git reader")
	}
	public := map[string][]byte{"known_hosts": s.files["known_hosts"], "git-reader.pub": []byte(s.public["git-reader"] + "\n")}
	if publish {
		if !s.HasPublisher() || s.public["git-bootstrap"] == "" {
			return gitaccess.Profile{}, errors.New("publication requires git-bootstrap and git-reader")
		}
		p.Dir = filepath.Join(base, "publish")
		p.Bootstrap = s.files["git-bootstrap"]
		public["git-bootstrap.pub"] = []byte(s.public["git-bootstrap"] + "\n")
	}
	if err := recovery.Install(p.Dir, public); err != nil {
		return gitaccess.Profile{}, err
	}
	return p, nil
}

// Scratch is a private directory scoped to the current session.
// Use a dedicated session when launching an interactive platform client.
func (s *Session) Scratch() (string, error) {
	if len(s.files) == 0 {
		return "", errors.New("closed credential session")
	}
	if s.temp == "" {
		// Keep Unix socket paths short and resolve macOS's /tmp symlink
		// before the no-follow directory checks in recovery.Install.
		base, err := filepath.EvalSymlinks("/tmp")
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

// DeliveryKeys returns only the identities projected into the cluster.
// The CLI publisher stays in the master session.
func (s *Session) DeliveryKeys(c instance.Config) (reader, hosts, writer []byte, err error) {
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
	keys := map[string]string{
		"git-reader":    s.public["git-reader"],
		"git-bootstrap": s.public["git-bootstrap"],
	}
	if key := s.public["git-writer"]; key != "" {
		keys["git-writer"] = key
	}
	return keys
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
