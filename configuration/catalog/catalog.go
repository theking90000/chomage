// Package catalog reads declaration contracts from namespaced CRDs.
package catalog

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
	v1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/kube-openapi/pkg/validation/spec"
	"k8s.io/kube-openapi/pkg/validation/strfmt"
	"k8s.io/kube-openapi/pkg/validation/validate"
)

type GroupKind struct {
	Group string `json:"group"`
	Kind  string `json:"kind"`
}

type ResourceKind struct{ Group, Kind, Resource, Version string }

func (d ResourceKind) APIVersion() string {
	if d.Version == "" {
		return ""
	}
	return d.Group + "/" + d.Version
}

type definition struct {
	kind ResourceKind
	spec *spec.Schema
	crd  *v1.CustomResourceDefinitionSpec
}

// ExternalDefinition identifies the owner of a validated extension CRD.
type ExternalDefinition struct {
	Owner, Name string
	Spec        v1.CustomResourceDefinitionSpec
}

// A Catalog is immutable and scoped to one approved selection.
type Catalog struct {
	byKind   map[GroupKind]definition
	kinds    []ResourceKind
	external []ExternalDefinition
}

// New accepts one namespaced CRD per file. Matching and ordering are independent
// of filenames. A conflict rejects the whole selection before it can grant access.
func New(files map[string][]byte) (*Catalog, error) {
	return read(files, false)
}

func read(files map[string][]byte, external bool) (*Catalog, error) {
	if len(files) == 0 {
		return nil, errors.New("empty schema selection")
	}
	c := &Catalog{byKind: map[GroupKind]definition{}}
	names := map[string]bool{}
	for _, path := range slices.Sorted(maps.Keys(files)) {
		dec := yaml.NewDecoder(bytes.NewReader(files[path]))
		var obj map[string]any
		if dec.Decode(&obj) != nil || dec.Decode(new(any)) != io.EOF {
			return nil, fmt.Errorf("%s must contain one CRD", path)
		}
		if external {
			meta, _ := obj["metadata"].(map[string]any)
			if len(meta) != 1 || meta["name"] == nil || len(obj) != 4 {
				return nil, fmt.Errorf("%s must contain only apiVersion, kind, metadata.name and spec", path)
			}
		}
		d, err := parse(obj)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		k := d.kind
		id := GroupKind{k.Group, k.Kind}
		name := k.Resource + "." + k.Group
		if _, exists := c.byKind[id]; exists || names[name] {
			return nil, fmt.Errorf("conflicting schema for %s or %s/%s", name, k.Group, k.Kind)
		}
		if !external {
			d.crd = nil
		}
		c.byKind[id] = d
		names[name] = true
		c.kinds = append(c.kinds, k)
	}
	slices.SortFunc(c.kinds, func(a, b ResourceKind) int {
		return strings.Compare(a.Resource+"."+a.Group, b.Resource+"."+b.Group)
	})
	return c, nil
}

func (c *Catalog) Kinds() []ResourceKind { return slices.Clone(c.kinds) }

func (c *Catalog) Lookup(id GroupKind) ResourceKind { return c.byKind[id].kind }

// UniqueKind returns the zero value if a kind is absent or ambiguous.
func (c *Catalog) UniqueKind(kind string) ResourceKind {
	var match ResourceKind
	for _, k := range c.kinds {
		if k.Kind == kind {
			if match.Kind != "" {
				return ResourceKind{}
			}
			match = k
		}
	}
	return match
}

// FieldType returns the OpenAPI type and format of a declared property.
// The path is relative to spec. An unknown field has no type.
func (c *Catalog) FieldType(id GroupKind, path []string) (string, string) {
	d, ok := c.byKind[id]
	if !ok {
		return "", ""
	}
	field := *d.spec
	for _, name := range path {
		field, ok = field.Properties[name]
		if !ok {
			return "", ""
		}
	}
	if len(field.Type) != 1 {
		return "", ""
	}
	return field.Type[0], field.Format
}

// ValidateSpec checks the original spec, before a typed decoder can coerce
// values. OpenAPI errors can include credentials, so never return them verbatim.
func (c *Catalog) ValidateSpec(id GroupKind, data map[string]any) error {
	d, ok := c.byKind[id]
	if !ok {
		return errors.New("unknown resource group or kind")
	}
	if validate.AgainstSchema(d.spec, data, strfmt.Default) != nil {
		return fmt.Errorf("spec does not match the %s %s schema", d.kind.APIVersion(), id.Kind)
	}
	return nil
}

func (c *Catalog) GroupResources(group string) []string {
	var resources []string
	for _, d := range c.kinds {
		if d.Group == group {
			resources = append(resources, d.Resource)
		}
	}
	return resources
}

// Extend builds a private catalog for one Git revision. A group has exactly
// one owner, even when two charts define different kinds in that group.
func (c *Catalog) Extend(owners map[string][]string) (*Catalog, error) {
	if len(owners) == 0 {
		return c, nil
	}
	out := &Catalog{byKind: maps.Clone(c.byKind), kinds: slices.Clone(c.kinds), external: slices.Clone(c.external)}
	for _, owner := range slices.Sorted(maps.Keys(owners)) {
		defs := map[string][]byte{}
		for i, raw := range owners[owner] {
			defs[fmt.Sprintf("definition %d", i+1)] = []byte(raw)
		}
		extra, err := read(defs, true)
		if err != nil {
			return nil, fmt.Errorf("schema owner %s, %w", owner, err)
		}
		for _, k := range extra.kinds {
			if !ExternalGroup(k.Group) || len(out.GroupResources(k.Group)) != 0 {
				return nil, fmt.Errorf("schema owner %s, group %s is reserved or already owned", owner, k.Group)
			}
			spec := extra.byKind[GroupKind{k.Group, k.Kind}].crd
			out.external = append(out.external, ExternalDefinition{owner, k.Resource + "." + k.Group, *spec})
		}
		maps.Copy(out.byKind, extra.byKind)
		out.kinds = append(out.kinds, extra.kinds...)
	}
	return out, nil
}

// ExternalDefinitions returns only the definitions added through Extend.
// Never let Kubernetes defaulting mutate the catalog.
func (c *Catalog) ExternalDefinitions() []ExternalDefinition {
	result := slices.Clone(c.external)
	for i := range result {
		result[i].Spec = *result[i].Spec.DeepCopy()
	}
	return result
}
