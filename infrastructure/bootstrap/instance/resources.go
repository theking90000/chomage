package instance

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/core/declarations"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/distribution"
)

func (c Config) permissionNames() []string { return slices.Sorted(maps.Keys(c.Permissions)) }

func (c Config) ClusterResource() coreapi.ClusterSpec {
	cl := c.Cluster
	s := coreapi.ClusterSpec{Network: cl.Network, Operator: cl.Operator, Talos: cl.Talos, Kubernetes: cl.Kubernetes, Flux: cl.Flux}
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

// Split chooses these names only for new files. Discovery is path independent.
const RootFile = "cluster.yaml"

func Load(path string) (Config, error) {
	f, err := resources.ReadFiles(path)
	if err != nil {
		return Config{}, err
	}
	return Compile(f)
}

func Compile(f resources.Files) (Config, error) { return compile(f, false) }

func Draft(f resources.Files) (Config, error) { return compile(f, true) }

func compile(f resources.Files, draft bool) (Config, error) {
	rr, err := reader.Parse(f)
	if err != nil {
		return Config{}, err
	}
	c := Config{Machines: map[string]coreapi.Machine{}}
	keys, err := declarations.KeysIn(rr)
	if err != nil {
		return Config{}, err
	}
	for _, r := range rr {
		id := r.Doc.ID()
		name := id.Name
		var spec map[string]any
		if err := r.Doc.Spec.Decode(&spec); err != nil {
			return Config{}, fmt.Errorf("%s document %d, %w", r.File, r.Index+1, resources.BadYAML(err))
		}
		// An unkeyed offline Cluster has no Git source. Represent its
		// omitted repository by the typed zero value for schema validation.
		if id.GroupKind() == (catalog.GroupKind{Group: coreapi.Group, Kind: "Cluster"}) && keys == nil && !r.HasSpecField("repository") {
			spec["repository"] = ""
		}
		if !catalog.ExternalGroup(id.Group) {
			if err := distribution.Catalog().ValidateSpec(id.GroupKind(), spec); err != nil {
				return Config{}, fmt.Errorf("%s document %d, %w", r.File, r.Index+1, err)
			}
		}
		if declarations.IsKey(r) {
			continue
		}
		if len(f[r.File]) > resources.MaxDocument {
			b, e := resources.Encode(&r.Doc.Spec)
			if e != nil || len(b) > resources.MaxDocument {
				return Config{}, errors.New("resource exceeds 1 MiB")
			}
		}
		switch id.GroupKind() {
		case catalog.GroupKind{Group: coreapi.Group, Kind: "Cluster"}:
			if c.Cluster.Name != "" {
				return Config{}, errors.New("only one Cluster is allowed per instance")
			}
			var s offlineCluster
			if err := r.Decode(&s); err != nil {
				return Config{}, err
			}
			if keys != nil && r.HasSpecField("trust") {
				return Config{}, errors.New("omit Cluster.spec.trust, bootstrap derives CA pins and observes the cluster identity")
			}
			c.Cluster = Cluster{Name: name, Network: s.Network, Operator: s.Operator, Talos: s.Talos, Kubernetes: s.Kubernetes, Flux: s.Flux, Trust: s.Trust}
			if s.Repository != "" {
				c.GitOps = &coreapi.GitOps{Repository: s.Repository, Branch: "main"}
			}
		case catalog.GroupKind{Group: coreapi.Group, Kind: "Registry"}:
			if err := decodeNamed(r, &c.Registries); err != nil {
				return Config{}, err
			}
		case catalog.GroupKind{Group: networkingapi.Group, Kind: "Network"}:
			if err := decodeNamed(r, &c.Networks); err != nil {
				return Config{}, err
			}
		case catalog.GroupKind{Group: networkingapi.Group, Kind: "NetworkMember"}:
			if err := decodeNamed(r, &c.NetworkMembers); err != nil {
				return Config{}, err
			}
		case catalog.GroupKind{Group: coreapi.Group, Kind: "KubernetesAccess"}:
			if err := decodeNamed(r, &c.KubernetesAccess); err != nil {
				return Config{}, err
			}
		case catalog.GroupKind{Group: networkingapi.Group, Kind: "ClusterAccess"}:
			if err := decodeNamed(r, &c.ClusterAccess); err != nil {
				return Config{}, err
			}
		case catalog.GroupKind{Group: coreapi.Group, Kind: "ClusterMember"}:
			if r.HasSpecField("cluster") {
				return Config{}, fmt.Errorf("ClusterMember %s belongs to the instance Cluster, omit spec.cluster", name)
			}
			if err := decodeNamed(r, &c.ClusterMembers); err != nil {
				return Config{}, err
			}
		case catalog.GroupKind{Group: coreapi.Group, Kind: "Machine"}:
			m, err := declarations.Machine(r, keys != nil)
			if err != nil {
				return Config{}, err
			}
			c.Machines[name] = m
		case catalog.GroupKind{Group: coreapi.Group, Kind: "RetiredMachine"}:
			var s coreapi.RetiredMachine
			if err := r.Decode(&s); err != nil {
				return Config{}, err
			}
			if c.Retired == nil {
				c.Retired = map[string]string{}
			}
			c.Retired[name] = s.UUID
		case catalog.GroupKind{Group: updaterapi.Group, Kind: "UpdatePolicy"}:
			if err := decodeNamed(r, &c.UpdatePolicies); err != nil {
				return Config{}, err
			}
		case catalog.GroupKind{Group: editorapi.Group, Kind: "Permission"}:
			if err := decodeNamed(r, &c.Permissions); err != nil {
				return Config{}, err
			}
		case catalog.GroupKind{Group: coreapi.Group, Kind: "Application"}:
			a, err := declarations.Application(r)
			if err != nil {
				return Config{}, err
			}
			if c.Applications == nil {
				c.Applications = map[string]coreapi.Application{}
			}
			c.Applications[name] = a
		default:
			c.untyped = append(c.untyped, resources.Resource[map[string]any]{APIVersion: r.Doc.APIVersion, Kind: id.Kind, Metadata: r.Doc.Metadata, Spec: spec})
		}
	}
	if c.Cluster.Name == "" {
		return Config{}, errors.New("one Cluster resource is required")
	}
	if keys != nil && c.GitOps == nil {
		return Config{}, errors.New("an encrypted instance requires a Cluster repository")
	}
	if err := coreapi.ValidateRegistryKeys(c.Registries, keys); err != nil {
		return Config{}, err
	}
	c.KeyDeliveries, err = keys.Deliveries(c.Applications)
	if err != nil {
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
func Split(c Config) (resources.Files, error) {
	if c.Cluster.Trust.Pending != "" || c.Cluster.Trust.Joining != "" || c.declaredMachines != nil ||
		c.Additional != nil || c.Tunnel != nil {
		return nil, errors.New("cannot serialize a runtime projection, use the original declarations")
	}
	if e := c.validate(true); e != nil {
		return nil, e
	}
	f := resources.Files{}
	add := func(kind, name, p string, spec any) error {
		data, e := resources.Encode(distribution.NewResource(kind, name, spec))
		if e == nil {
			if prev := f[p]; len(prev) > 0 {
				data = bytes.Join([][]byte{prev, data}, resources.DocumentSeparator(prev))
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
		if name == coreapi.PlatformName {
			path = RootFile
		}
		if e := add("Application", name, path, a); e != nil {
			return nil, e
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
		data, err := resources.Encode(doc)
		if err != nil {
			return nil, err
		}
		f[f.UnusedPath(doc.Kind+"-"+doc.Metadata.Name)] = data
	}
	return f, nil
}
