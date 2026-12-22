// Package catalog reads declaration contracts from the CRDs selected for a distribution.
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
}

// A Catalog is immutable. No instance file or live discovery result can add a kind.
type Catalog struct {
	byKind map[GroupKind]definition
	kinds  []ResourceKind
}

// New accepts one namespaced CRD per file. Matching and ordering are independent
// of filenames. A conflict rejects the whole selection before it can grant access.
func New(files map[string][]byte) (*Catalog, error) {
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
