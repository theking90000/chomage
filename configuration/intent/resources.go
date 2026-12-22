package intent

import (
	"bytes"
	"errors"
	"fmt"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/catalog"
)

func (c Config) ClusterResource() coreapi.ClusterSpec {
	cl := c.Cluster
	s := coreapi.ClusterSpec{Network: cl.Network, Operator: cl.Operator, Updater: cl.Updater, Talos: cl.Talos, Kubernetes: cl.Kubernetes, Flux: cl.Flux}
	if g := c.GitOps; g != nil {
		s.Repository = g.Repository
	}
	return s
}

// Unkeyed offline fixtures can include synthetic trust. A live Cluster
// declaration cannot supply or export these observations.
type offlineCluster struct {
	coreapi.ClusterSpec `yaml:",inline"`
	Trust               Trust `yaml:"trust,omitempty"`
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
	rr, c, err := f.collection()
	if err != nil {
		return Config{}, err
	}
	c.Machines = map[string]Machine{}
	selected := c.Catalog()
	keys, err := keysIn(rr)
	if err != nil {
		return Config{}, err
	}
	for _, r := range rr {
		id := r.doc.ID()
		name := id.Name
		var spec map[string]any
		if err := r.doc.Spec.Decode(&spec); err != nil {
			return Config{}, fmt.Errorf("%s document %d, %w", r.file, r.index+1, badYAML(err))
		}
		// An unkeyed offline Cluster has no Git source. Represent its
		// omitted repository by the typed zero value for schema validation.
		if id.GroupKind() == (GroupKind{CoreGroup, "Cluster"}) && keys == nil && !r.hasSpecField("repository") {
			spec["repository"] = ""
		}
		if err := selected.ValidateSpec(catalog.GroupKind(id.GroupKind()), spec); err != nil {
			return Config{}, fmt.Errorf("%s document %d, %w", r.file, r.index+1, err)
		}
		if r.isKey() {
			continue
		}
		if len(f[r.file]) > MaxDocument {
			b, e := Encode(&r.doc.Spec)
			if e != nil || len(b) > MaxDocument {
				return Config{}, errors.New("resource exceeds 1 MiB")
			}
		}
		switch id.GroupKind() {
		case GroupKind{CoreGroup, "ApplicationAPI"}:
			// Already decoded during catalog selection.
		case GroupKind{CoreGroup, "Cluster"}:
			if c.Cluster.Name != "" {
				return Config{}, errors.New("only one Cluster is allowed per instance")
			}
			var s offlineCluster
			if err := content(r, &s); err != nil {
				return Config{}, err
			}
			if keys != nil && r.hasSpecField("trust") {
				return Config{}, errors.New("omit Cluster.spec.trust, bootstrap derives CA pins and observes the cluster identity")
			}
			c.Cluster = Cluster{Name: name, Network: s.Network, Operator: s.Operator, Updater: s.Updater, Talos: s.Talos, Kubernetes: s.Kubernetes, Flux: s.Flux, Trust: s.Trust}
			if s.Repository != "" {
				c.GitOps = &GitOps{Repository: s.Repository, Branch: "main"}
			}
		case GroupKind{CoreGroup, "Registry"}:
			if err := decodeNamed(r, &c.Registries); err != nil {
				return Config{}, err
			}
		case GroupKind{NetworkingGroup, "Network"}:
			if err := decodeNamed(r, &c.Networks); err != nil {
				return Config{}, err
			}
		case GroupKind{NetworkingGroup, "NetworkMember"}:
			if err := decodeNamed(r, &c.NetworkMembers); err != nil {
				return Config{}, err
			}
		case GroupKind{CoreGroup, "KubernetesAccess"}:
			if err := decodeNamed(r, &c.KubernetesAccess); err != nil {
				return Config{}, err
			}
		case GroupKind{NetworkingGroup, "ClusterAccess"}:
			if err := decodeNamed(r, &c.ClusterAccess); err != nil {
				return Config{}, err
			}
		case GroupKind{CoreGroup, "ClusterMember"}:
			if r.hasSpecField("cluster") {
				return Config{}, fmt.Errorf("ClusterMember %s belongs to the instance Cluster, omit spec.cluster", name)
			}
			if err := decodeNamed(r, &c.ClusterMembers); err != nil {
				return Config{}, err
			}
		case GroupKind{CoreGroup, "Machine"}:
			if r.hasSpecField("address") {
				return Config{}, fmt.Errorf("Machine %s specifies spec.address, move the Debian SSH target to spec.provisioning.address or omit it for an installed host", name)
			}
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
		case GroupKind{CoreGroup, "RetiredMachine"}:
			var s coreapi.RetiredMachine
			if err := content(r, &s); err != nil {
				return Config{}, err
			}
			if c.Retired == nil {
				c.Retired = map[string]string{}
			}
			c.Retired[name] = s.UUID
		case GroupKind{UpdaterGroup, "UpdatePolicy"}:
			if err := decodeNamed(r, &c.UpdatePolicies); err != nil {
				return Config{}, err
			}
		case GroupKind{EditorGroup, "Permission"}:
			if err := decodeNamed(r, &c.Permissions); err != nil {
				return Config{}, err
			}
		case GroupKind{CoreGroup, "Application"}:
			var a Application
			if err := content(r, &a); err != nil {
				return Config{}, err
			}
			if a.Digest == "" && r.hasSpecField("digest") {
				return Config{}, fmt.Errorf("%s %s, spec.digest cannot be empty", r.doc.Kind, name)
			}
			if a.Namespace == "" && r.hasSpecField("namespace") {
				return Config{}, fmt.Errorf("Application %s, omit spec.namespace to use the default", name)
			}
			if c.Applications == nil {
				c.Applications = map[string]Application{}
			}
			c.Applications[name] = a
		default:
			c.untyped = append(c.untyped, Resource[map[string]any]{r.doc.APIVersion, id.Kind, r.doc.Metadata, spec})
		}
	}
	if c.Cluster.Name == "" {
		return Config{}, errors.New("one Cluster resource is required")
	}
	if keys != nil && c.GitOps == nil {
		return Config{}, errors.New("an encrypted instance requires a Cluster repository")
	}
	if err := c.validateRegistryKeys(keys); err != nil {
		return Config{}, err
	}
	if err := c.bind(keys); err != nil {
		return Config{}, err
	}
	if err := c.validate(draft); err != nil {
		return Config{}, err
	}
	return c, nil
}

// Split chooses convenient names for new files. Reading never assumes them.
func Split(c Config) (Files, error) {
	if c.Cluster.Trust.Pending != "" || c.Cluster.Trust.Joining != "" || c.declaredMachines != nil ||
		c.Additional != nil || c.Tunnel != nil {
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
	for name, grant := range c.KubernetesAccess {
		if err := add("KubernetesAccess", name, "kubernetesaccess-"+name+".yaml", grant); err != nil {
			return nil, err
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
		if e := add("RetiredMachine", name, "machine-"+name+".yaml", coreapi.RetiredMachine{UUID: id}); e != nil {
			return nil, e
		}
	}
	for name, a := range c.Applications {
		path := "app-" + name + ".yaml"
		if name == PlatformName {
			path = RootFile
		}
		if e := add("Application", name, path, a); e != nil {
			return nil, e
		}
	}
	for name, api := range c.ApplicationAPIs {
		if err := add("ApplicationAPI", name, "app-"+name+".yaml", api); err != nil {
			return nil, err
		}
	}
	for name, policy := range c.UpdatePolicies {
		if err := add("UpdatePolicy", name, "updatepolicy-"+name+".yaml", policy); err != nil {
			return nil, err
		}
	}
	for _, name := range c.permissionNames() {
		p := c.Permissions[name]
		if err := add("Permission", name, "app-"+p.Application+".yaml", p); err != nil {
			return nil, err
		}
	}
	for _, doc := range c.untyped {
		data, err := Encode(doc)
		if err != nil {
			return nil, err
		}
		f[f.unusedPath(doc.Kind+"-"+doc.Metadata.Name)] = data
	}
	return f, nil
}
