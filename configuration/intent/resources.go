package intent

import (
	"bytes"
	"errors"
	"fmt"

	"go.yaml.in/yaml/v3"
)

type ClusterSpec struct {
	Network           string         `yaml:"network,omitempty"`
	Operator          OperatorConfig `yaml:"operator,omitempty"`
	Registry          string         `yaml:"registry,omitempty"`
	Repository        string         `yaml:"repository,omitempty"`
	Charts            string         `yaml:"charts,omitempty"`
	Talos             string         `yaml:"talos"`
	Kubernetes        string         `yaml:"kubernetes"`
	Flux              string         `yaml:"flux"`
	SyncNamespace     string         `yaml:"syncNamespace,omitempty"`
	WorkloadNamespace string         `yaml:"workloadNamespace,omitempty"`
}

const (
	DefaultSync      = "chomage-sync"
	DefaultWorkloads = "chomage-apps"
)

func (c Config) ClusterResource() ClusterSpec {
	cl := c.Cluster
	s := ClusterSpec{Network: cl.Network, Operator: cl.Operator, Talos: cl.Talos, Kubernetes: cl.Kubernetes, Flux: cl.Flux, Charts: c.Charts}
	if c.Registry != "" {
		s.Registry = c.Registry
		s.Charts = ""
	}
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

// Unkeyed offline fixtures can include synthetic trust. A live Cluster
// declaration cannot supply or export these observations.
type offlineCluster struct {
	ClusterSpec `yaml:",inline"`
	Trust       Trust `yaml:"trust,omitempty"`
}

type retiredSpec struct {
	UUID string `yaml:"uuid"`
}

func (r location) hasSpecField(name string) bool {
	for i := 0; i < len(r.doc.Spec.Content); i += 2 {
		if r.doc.Spec.Content[i].Value == name {
			return true
		}
	}
	return false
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

func (f Files) Compile() (Config, error) { return f.compile(false) }
func (f Files) Draft() (Config, error)   { return f.compile(true) }
func (f Files) compile(draft bool) (Config, error) {
	rr, err := f.resources()
	if err != nil {
		return Config{}, err
	}
	c := Config{Machines: map[string]Machine{}}
	keys, err := keysIn(rr)
	if err != nil {
		return Config{}, err
	}
	for _, r := range rr {
		name := r.doc.Metadata.Name
		if r.doc.Kind == "Key" {
			continue
		}
		if len(f[r.file]) > MaxDocument {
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
			var s offlineCluster
			// Default only omitted fields. Explicit values must pass namespace validation.
			s.SyncNamespace, s.WorkloadNamespace = DefaultSync, DefaultWorkloads
			if err := content(r, &s); err != nil {
				return Config{}, err
			}
			if keys != nil && r.hasSpecField("trust") {
				return Config{}, errors.New("omit Cluster.spec.trust, bootstrap derives CA pins and observes the cluster identity")
			}
			c.Cluster = Cluster{Name: name, Network: s.Network, Operator: s.Operator, Talos: s.Talos, Kubernetes: s.Kubernetes, Flux: s.Flux, Trust: s.Trust}
			c.Charts = s.Charts
			c.Registry = s.Registry
			if s.Repository != "" {
				c.GitOps = &GitOps{Repository: s.Repository, Branch: "main", SyncNamespace: s.SyncNamespace, WorkloadNamespace: s.WorkloadNamespace}
			} else if r.hasSpecField("syncNamespace") || r.hasSpecField("workloadNamespace") {
				return Config{}, errors.New("namespaces require a repository")
			}
		case "Registry":
			if err := decodeNamed(r, &c.Registries); err != nil {
				return Config{}, err
			}
		case "Network":
			if err := decodeNamed(r, &c.Networks); err != nil {
				return Config{}, err
			}
		case "NetworkMember":
			if err := decodeNamed(r, &c.NetworkMembers); err != nil {
				return Config{}, err
			}
		case "ClusterAccess":
			if err := decodeNamed(r, &c.ClusterAccess); err != nil {
				return Config{}, err
			}
		case "ClusterMember":
			if err := decodeNamed(r, &c.ClusterMembers); err != nil {
				return Config{}, err
			}
		case "Tunnel":
			if keys != nil {
				return Config{}, errors.New("Tunnel is only supported offline, declare Network and NetworkMember resources with explicit addresses")
			}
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
			if keys != nil && r.hasSpecField("role") {
				return Config{}, fmt.Errorf("Machine %s specifies a role, move it to ClusterMember", name)
			}
			if m.NeedsDiscovery() && r.hasSpecField("identity") {
				return Config{}, errors.New("omit identity for discovery or supply every hardware pin")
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
			if a.Digest == "" && r.hasSpecField("digest") {
				return Config{}, fmt.Errorf("%s %s, spec.digest cannot be empty", r.doc.Kind, name)
			}
			if c.Applications == nil {
				c.Applications = map[string]Application{}
			}
			c.Applications[name] = a
		}
	}
	if c.Cluster.Name == "" {
		return Config{}, errors.New("one Cluster resource is required")
	}
	if keys != nil && c.GitOps == nil {
		return Config{}, errors.New("an encrypted instance requires a Cluster repository")
	}
	if c.Tunnel != nil && len(c.Networks) > 0 {
		return Config{}, errors.New("cannot combine an offline Tunnel with Network declarations")
	}
	if err := c.resolveRegistry(keys); err != nil {
		return Config{}, err
	}
	if err := c.bind(keys); err != nil {
		return Config{}, err
	}
	if _, a, ok := c.RepositoryClient(); ok && keys != nil && (keys["git-reader"].Type != "ssh" || a.Repository.Access == "write" && keys["git-writer"].Type != "ssh") {
		return Config{}, errors.New("the repository application requires git-reader and a dedicated git-writer Key for write access")
	}
	if err := c.validate(draft); err != nil {
		return Config{}, err
	}
	return c, nil
}

// Split chooses convenient names for new files. Reading never assumes them.
func Split(c Config) (Files, error) {
	if c.Cluster.Trust.Pending != "" || c.Cluster.Trust.Joining != "" || c.declaredMachines != nil ||
		c.Additional != nil || c.Tunnel != nil && (c.Tunnel.Members != nil || c.Tunnel.External != nil) {
		return nil, errors.New("cannot serialize a runtime projection, use the original declarations")
	}
	if e := c.validate(true); e != nil {
		return nil, e
	}
	f := Files{}
	add := func(kind, name, p string, spec any) error {
		data, e := Encode(NewResource(kind, name, spec))
		if e == nil {
			if prev := f[p]; len(prev) > 0 {
				data = bytes.Join([][]byte{prev, data}, documentSeparator(prev))
			}
			f[p] = data
		}
		return e
	}
	if e := add("Cluster", c.Cluster.Name, RootFile, offlineCluster{c.ClusterResource(), c.Cluster.Trust}); e != nil {
		return nil, e
	}
	if t := c.Tunnel; t != nil {
		if e := add("Tunnel", t.Name, "tunnel.yaml", t); e != nil {
			return nil, e
		}
	}
	for name, r := range c.Registries {
		if err := add("Registry", name, "registry-"+name+".yaml", r); err != nil {
			return nil, err
		}
	}
	for name, n := range c.Networks {
		if e := add("Network", name, "network-"+name+".yaml", n); e != nil {
			return nil, e
		}
	}
	for name, n := range c.NetworkMembers {
		if e := add("NetworkMember", name, "networkmember-"+name+".yaml", n); e != nil {
			return nil, e
		}
	}
	for name, grant := range c.ClusterAccess {
		if err := add("ClusterAccess", name, "clusteraccess-"+name+".yaml", grant); err != nil {
			return nil, err
		}
	}
	for name, n := range c.ClusterMembers {
		if e := add("ClusterMember", name, "clustermember-"+name+".yaml", n); e != nil {
			return nil, e
		}
	}
	for name, m := range c.Machines {
		if len(c.ClusterMembers) > 0 {
			m.Role = ""
		}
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
		path := "app-" + name + ".yaml"
		if name == PlatformName {
			path = RootFile
		}
		if e := add(a.Kind(), name, path, spec); e != nil {
			return nil, e
		}
	}
	return f, nil
}
