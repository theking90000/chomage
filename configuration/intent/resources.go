package intent

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"filippo.io/age"
	"filippo.io/age/armor"
	"go.yaml.in/yaml/v3"
	"golang.org/x/crypto/ssh"
)

type ClusterSpec struct {
	Repository        string `yaml:"repository,omitempty"`
	Charts            string `yaml:"charts,omitempty"`
	Talos             string `yaml:"talos"`
	Kubernetes        string `yaml:"kubernetes"`
	Flux              string `yaml:"flux"`
	Trust             Trust  `yaml:"trust,omitempty"`
	SyncNamespace     string `yaml:"syncNamespace,omitempty"`
	WorkloadNamespace string `yaml:"workloadNamespace,omitempty"`
}

const (
	DefaultSync      = "chomage-sync"
	DefaultWorkloads = "chomage-apps"
)

func (c Config) ClusterResource() ClusterSpec {
	cl := c.Cluster
	s := ClusterSpec{Talos: cl.Talos, Kubernetes: cl.Kubernetes, Flux: cl.Flux, Trust: cl.Trust, Charts: c.Charts}
	if g := c.GitOps; g != nil {
		s.Repository = g.Repository
		if g.SyncNamespace != DefaultSync {
			s.SyncNamespace = g.SyncNamespace
		}
		if g.WorkloadNamespace != DefaultWorkloads {
			s.WorkloadNamespace = g.WorkloadNamespace
		}
	}
	return s
}

// Keyring describes only public enrollment information and an authenticated,
// password- or key-protected age ciphertext. It is not a Kubernetes Secret.
type Keyring struct {
	PublicKeys    map[string]string `yaml:"publicKeys"`
	SOPSRecipient string            `yaml:"sopsRecipient"`
	Encrypted     string            `yaml:"encrypted"`
}

func (k Keyring) Ciphertext() ([]byte, error) {
	fail := errors.New("invalid Keyring public information or age ciphertext")
	if _, e := age.ParseX25519Recipient(k.SOPSRecipient); e != nil || k.PublicKeys["machine"] == "" {
		return nil, fail
	}
	seen := map[string]bool{}
	for role, s := range k.PublicKeys {
		switch role {
		case "machine", "flux", "publisher", "dashboard":
		default:
			return nil, fail
		}
		pub, _, _, _, e := ssh.ParseAuthorizedKey([]byte(s))
		if e != nil || pub.Type() != ssh.KeyAlgoED25519 || string(ssh.MarshalAuthorizedKey(pub)) != s+"\n" || seen[s] {
			return nil, fail
		}
		seen[s] = true
	}
	b, e := io.ReadAll(io.LimitReader(armor.NewReader(strings.NewReader(k.Encrypted)), (4<<20)+1))
	if e != nil || len(b) > 4<<20 {
		return nil, fail
	}
	h, e := age.ExtractHeader(bytes.NewReader(b))
	if e != nil || len(b) <= len(h)+32 || !bytes.HasPrefix(b, h) {
		return nil, fail
	}
	return b, nil
}

type retiredSpec struct {
	UUID string `yaml:"uuid"`
}

func content(r location, out any) error {
	data, e := Encode(&r.doc.Spec)
	if e != nil {
		return e
	}
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(out); err != nil {
		return fmt.Errorf("%s document %d, %w", r.file, r.index+1, badYAML(err))
	}
	return nil
}

// Keyring selects the only archive for this cluster regardless of path.
func (f Files) Keyring(cluster string) (*Keyring, error) {
	rr, e := f.resources()
	if e != nil {
		return nil, e
	}
	var found *Keyring
	for _, r := range rr {
		if r.doc.Kind != "Keyring" {
			continue
		}
		var k Keyring
		if found != nil || r.doc.Metadata.Name != cluster || content(r, &k) != nil {
			return nil, errors.New("expected one Keyring matching the cluster")
		}
		if _, e := k.Ciphertext(); e != nil {
			return nil, e
		}
		found = &k
	}
	return found, nil
}

func (f Files) Compile() (Config, error) { return f.compile(false) }
func (f Files) Draft() (Config, error)   { return f.compile(true) }
func (f Files) compile(draft bool) (Config, error) {
	rr, err := f.resources()
	if err != nil {
		return Config{}, err
	}
	c := Config{Machines: map[string]Machine{}}
	keyName := ""
	var roles map[string]string
	for _, r := range rr {
		name := r.doc.Metadata.Name
		if r.doc.Kind != "Keyring" && r.doc.Spec.Kind != 0 && len(f[r.file]) > MaxDocument {
			b, e := Encode(&r.doc.Spec)
			if e != nil || len(b) > MaxDocument {
				return Config{}, errors.New("resource exceeds 1 MiB")
			}
		}
		switch r.doc.Kind {
		case "Cluster":
			if c.Cluster.Name != "" {
				return Config{}, errors.New("only one Cluster is allowed per instance")
			}
			var s ClusterSpec
			if err := content(r, &s); err != nil {
				return Config{}, err
			}
			c.Cluster = Cluster{Name: name, Talos: s.Talos, Kubernetes: s.Kubernetes, Flux: s.Flux, Trust: s.Trust}
			c.Charts = s.Charts
			if s.Repository != "" {
				if s.SyncNamespace == "" {
					s.SyncNamespace = DefaultSync
				}
				if s.WorkloadNamespace == "" {
					s.WorkloadNamespace = DefaultWorkloads
				}
				c.GitOps = &GitOps{Repository: s.Repository, Branch: "main", SyncNamespace: s.SyncNamespace, WorkloadNamespace: s.WorkloadNamespace}
			} else if s.SyncNamespace != "" || s.WorkloadNamespace != "" {
				return Config{}, errors.New("namespaces require a repository")
			}
		case "Tunnel":
			if c.Tunnel != nil {
				return Config{}, errors.New("only one Tunnel is allowed per instance")
			}
			var network Tunnel
			if err := content(r, &network); err != nil {
				return Config{}, err
			}
			network.Name = name
			c.Tunnel = &network
		case "Machine":
			var m Machine
			if err := content(r, &m); err != nil {
				return Config{}, err
			}
			if m.NeedsDiscovery() {
				for i, k := range r.doc.Spec.Content {
					if i%2 == 0 && k.Value == "identity" {
						return Config{}, errors.New("omit identity for discovery or supply every hardware pin")
					}
				}
			}
			c.Machines[name] = m
		case "RetiredMachine":
			var s retiredSpec
			if err := content(r, &s); err != nil {
				return Config{}, err
			}
			if c.Retired == nil {
				c.Retired = map[string]string{}
			}
			c.Retired[name] = s.UUID
		case "Application", "RepositoryApplication":
			if _, duplicate := c.Applications[name]; duplicate {
				return Config{}, fmt.Errorf("duplicate application named %s", name)
			}
			var a Application
			if r.doc.Kind == "RepositoryApplication" {
				var protected repositoryApplication
				if err := content(r, &protected); err != nil {
					return Config{}, err
				}
				a = protected.Application
				a.Repository = &protected.RepositoryGrant
			} else if err := content(r, &a); err != nil {
				return Config{}, err
			}
			if c.Applications == nil {
				c.Applications = map[string]Application{}
			}
			c.Applications[name] = a
		case "Keyring":
			var k Keyring
			if keyName != "" || content(r, &k) != nil {
				return Config{}, errors.New("expected one valid Keyring")
			}
			if _, e := k.Ciphertext(); e != nil {
				return Config{}, e
			}
			keyName = name
			roles = k.PublicKeys
		}
	}
	if c.Cluster.Name == "" {
		return Config{}, errors.New("one Cluster resource is required")
	}
	if keyName != "" && keyName != c.Cluster.Name {
		return Config{}, errors.New("Keyring name must match Cluster name")
	}
	if _, a, ok := c.RepositoryClient(); ok && roles != nil && (roles["flux"] == "" || a.Repository.Access == "write" && roles["dashboard"] == "") {
		return Config{}, errors.New("the repository application requires matching Flux reader and optional dashboard writer identities in the Keyring")
	}
	if err := c.validate(draft); err != nil {
		return Config{}, err
	}
	return c, nil
}

// Split chooses convenient names for new files. Reading never assumes them.
func Split(c Config) (Files, error) {
	if e := c.validate(true); e != nil {
		return nil, e
	}
	f := Files{}
	add := func(kind, name, p string, spec any) error {
		data, e := Encode(NewResource(kind, name, spec))
		if e == nil {
			f[p] = data
		}
		return e
	}
	if e := add("Cluster", c.Cluster.Name, RootFile, c.ClusterResource()); e != nil {
		return nil, e
	}
	if t := c.Tunnel; t != nil {
		if e := add("Tunnel", t.Name, "tunnel.yaml", t); e != nil {
			return nil, e
		}
	}
	for name, m := range c.Machines {
		if e := add("Machine", name, "machine-"+name+".yaml", m); e != nil {
			return nil, e
		}
	}
	for name, id := range c.Retired {
		if e := add("RetiredMachine", name, "machine-"+name+".yaml", retiredSpec{id}); e != nil {
			return nil, e
		}
	}
	for name, a := range c.Applications {
		var spec any = a
		if a.Repository != nil {
			spec = repositoryApplication{a, *a.Repository}
		}
		if e := add(a.Kind(), name, "app-"+name+".yaml", spec); e != nil {
			return nil, e
		}
	}
	return f, nil
}
