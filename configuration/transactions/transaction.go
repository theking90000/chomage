// Package transactions reads and edits declarations by resource identity.
package transactions

import (
	"errors"
	"maps"
	"reflect"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/resources"
)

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

func (op Operation) Identity() resources.ResourceID {
	return resources.ResourceID{Group: op.Group, Kind: op.Kind, Name: op.Name}
}

// List returns authored specs, including sensitive data. A non-nil catalog
// restricts the result to the exact versions available to the caller.
func List(reader resources.Reader, files resources.Files, selected *catalog.Catalog) (map[resources.ResourceID]map[string]any, error) {
	specs, err := reader.Specs(files, selected)
	if err != nil {
		return nil, err
	}
	out := make(map[resources.ResourceID]map[string]any, len(specs))
	for id, node := range specs {
		var spec map[string]any
		if node.Decode(&spec) != nil {
			return nil, errors.New("invalid resource spec")
		}
		out[id] = spec
	}
	return out, nil
}

// Stage applies one operation per resource to a private candidate. On success
// it reports every targeted identity, including unchanged specs. The caller
// validates the complete collection before publishing it.
func Stage(reader resources.Reader, files resources.Files, selected *catalog.Catalog, ops []Operation) (map[resources.ResourceID]bool, error) {
	if len(ops) == 0 || len(ops) > resources.MaxFiles {
		return nil, errors.New("invalid transaction size")
	}
	specs, err := reader.Specs(files, selected)
	if err != nil {
		return nil, err
	}
	edited := make(map[resources.ResourceID]bool, len(ops))
	changes := map[resources.ResourceID]*yaml.Node{}
	var creates []Operation
	for _, op := range ops {
		id := op.Identity()
		if selected == nil || selected.Lookup(id.GroupKind()).APIVersion() == "" {
			return nil, errors.New("unknown resource group or kind")
		}
		if edited[id] {
			return nil, errors.New("multiple operations on the same resource")
		}
		edited[id] = true
		node, exists := specs[id]
		switch {
		case op.Op == "create" && !exists && op.Spec != nil && op.Patch == nil:
			creates = append(creates, op)
		case op.Op == "delete" && exists && op.Patch == nil && op.Spec == nil:
			changes[id] = nil
		case op.Op == "patch" && exists && op.Patch != nil && op.Spec == nil:
			var patch yaml.Node
			if patch.Encode(op.Patch) != nil {
				return nil, errors.New("invalid spec patch")
			}
			if merge(&node, &patch) {
				changes[id] = &node
			}
		default:
			return nil, errors.New("invalid resource operation or unexpected resource existence")
		}
	}
	if len(changes) == 0 && len(creates) == 0 {
		return edited, nil
	}
	// A later declaration can fail even after earlier patches succeeded.
	// The reader replaces streams without modifying their original bytes.
	next := maps.Clone(files)
	if len(changes) != 0 {
		if err := reader.StageSpecs(next, changes); err != nil {
			return nil, err
		}
	}
	for _, op := range creates {
		if _, err := reader.StageDeclaration(next, selected, op.Identity(), op.Spec); err != nil {
			return nil, err
		}
	}
	clear(files)
	maps.Copy(files, next)
	return edited, nil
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
