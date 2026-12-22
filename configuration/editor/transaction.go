// Package editor prepares resource transactions without Git, credentials or UI.
package editor

import (
	"errors"
	"maps"
	"reflect"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/intent"
)

type Identity = intent.ResourceID

// Operation targets exactly one resource. Patch is a JSON merge patch on
// spec alone. Neither a path nor metadata can be changed through a patch.
type Operation struct {
	Op    string         `json:"op"`
	Group string         `json:"group"`
	Kind  string         `json:"kind"`
	Name  string         `json:"name"`
	Spec  map[string]any `json:"spec,omitempty"`
	Patch map[string]any `json:"patch,omitempty"`
}

func (op Operation) Identity() Identity {
	return Identity{Group: op.Group, Kind: op.Kind, Name: op.Name}
}

// List returns the authored specs including Keys. Authorize and filter
// the result before exposing any of it to a caller.
func List(files intent.Files) (map[Identity]map[string]any, error) {
	return ListWithCatalog(files, nil)
}

// ListWithCatalog omits pending declarations so in-cluster reads cannot
// report a spec as another version of the same kind.
func ListWithCatalog(files intent.Files, selected *catalog.Catalog) (map[Identity]map[string]any, error) {
	if _, err := files.Draft(); err != nil {
		return nil, err
	}
	specs, err := files.SpecsWithCatalog(selected)
	if err != nil {
		return nil, err
	}
	out := make(map[Identity]map[string]any, len(specs))
	for id, node := range specs {
		var spec map[string]any
		if node.Decode(&spec) != nil {
			return nil, errors.New("invalid resource spec")
		}
		out[id] = spec
	}
	return out, nil
}

// Transact checks both ends of a change. Stage only through Files methods,
// which replace streams without mutating shared bytes. The intermediate
// collection may have unresolved references.
func Transact(files intent.Files, stage func(intent.Files) error) (intent.Files, intent.Config, error) {
	before, err := files.Draft()
	if err != nil {
		return nil, intent.Config{}, err
	}
	next := maps.Clone(files)
	if err := stage(next); err != nil {
		return nil, intent.Config{}, err
	}
	c, err := next.Draft()
	if err != nil {
		return nil, intent.Config{}, err
	}
	// Flux uninstalls a release when its target namespace changes.
	for name, app := range c.Applications {
		if old, exists := before.Applications[name]; exists && old.Namespace != app.Namespace {
			return nil, intent.Config{}, errors.New("Application placement is immutable. Migrate the workload and data explicitly")
		}
	}
	return next, c, nil
}

// Prepare applies one operation per identity against the same source revision.
func Prepare(files intent.Files, ops []Operation) (intent.Files, error) {
	return PrepareWithCatalog(files, ops, intent.DistributionCatalog())
}

// PrepareWithCatalog requires observed schemas for the resources being
// changed. The rest of the checkout can still contain pending APIs.
func PrepareWithCatalog(files intent.Files, ops []Operation, selected *catalog.Catalog) (intent.Files, error) {
	edited := map[Identity]bool{}
	next, c, err := Transact(files, func(f intent.Files) error {
		return stage(f, selected, edited, ops)
	})
	if err != nil {
		return nil, err
	}
	if err := c.ValidateExternalEdits(selected, edited); err != nil {
		return nil, err
	}
	return next, nil
}

// Stage applies operations within an open Transact callback. This lets CLI
// editors combine spec patches with typed declarations before validation.
func Stage(f intent.Files, ops ...Operation) error {
	return stage(f, intent.DistributionCatalog(), map[Identity]bool{}, ops)
}

func stage(f intent.Files, selected *catalog.Catalog, seen map[Identity]bool, ops []Operation) error {
	if len(ops) == 0 || len(ops) > intent.MaxFiles {
		return errors.New("invalid transaction size")
	}
	specs, err := f.SpecsWithCatalog(selected)
	if err != nil {
		return err
	}
	changes := map[Identity]*yaml.Node{}
	var creates []Operation
	for _, op := range ops {
		id := op.Identity()
		if selected == nil || selected.Lookup(catalog.GroupKind(id.GroupKind())).APIVersion() == "" {
			return errors.New("unknown resource group or kind")
		}
		if seen[id] {
			return errors.New("multiple operations on the same resource")
		}
		seen[id] = true
		node, exists := specs[id]
		switch {
		case op.Op == "create" && !exists && op.Spec != nil && op.Patch == nil:
			creates = append(creates, op)
		case op.Op == "delete" && exists && op.Patch == nil && op.Spec == nil:
			changes[id] = nil
		case op.Op == "patch" && exists && op.Patch != nil && op.Spec == nil:
			var patch yaml.Node
			if patch.Encode(op.Patch) != nil {
				return errors.New("invalid spec patch")
			}
			if merge(&node, &patch) {
				changes[id] = &node
			}
		default:
			return errors.New("invalid resource operation or unexpected resource existence")
		}
	}
	if len(changes) != 0 {
		if err := f.StageSpecs(changes); err != nil {
			return err
		}
	}
	for _, op := range creates {
		if _, err := f.StageDeclarationWithCatalog(selected, op.Identity(), op.Spec); err != nil {
			return err
		}
	}
	return nil
}

// Merge into the original syntax tree to keep key order, comments and style.
// A semantic no-op must never trigger even a formatting-only diff.
func merge(dst, patch *yaml.Node) bool {
	if patch.Kind != yaml.MappingNode {
		var a, b any
		if dst.Decode(&a) == nil && patch.Decode(&b) == nil && reflect.DeepEqual(a, b) {
			return false
		}
		if dst.Tag == "!!str" && patch.Tag == "!!str" && dst.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0 {
			patch.Style = dst.Style
		}
		patch.HeadComment, patch.LineComment, patch.FootComment = dst.HeadComment, dst.LineComment, dst.FootComment
		*dst = *patch
		return true
	}
	changed := dst.Kind != yaml.MappingNode
	if changed {
		dst.Kind, dst.Tag, dst.Style, dst.Value, dst.Content = yaml.MappingNode, "!!map", 0, "", nil
	}
	for i := 0; i < len(patch.Content); i += 2 {
		key, value := patch.Content[i], patch.Content[i+1]
		j := 0
		for j < len(dst.Content) && dst.Content[j].Value != key.Value {
			j += 2
		}
		if value.Tag == "!!null" {
			if j < len(dst.Content) {
				dst.Content = slices.Delete(dst.Content, j, j+2)
				changed = true
			}
			continue
		}
		if j == len(dst.Content) {
			dst.Content = append(dst.Content, key, new(yaml.Node))
			changed = true
		}
		if merge(dst.Content[j+1], value) {
			changed = true
		}
	}
	return changed
}
