package main

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/theking90000/chomage/applications/auto-updater/policy"
	"github.com/theking90000/chomage/packages/git/editor"
	"go.yaml.in/yaml/v4"
)

// The editor only patches spec. Combine its changes and the metadata edits in
// a private index so the real index and checkout receive one atomic git apply.
func policyPatch(head string, patch []byte, updates map[editor.ID]string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "chomage-index-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	run := func(input []byte, args ...string) ([]byte, error) {
		cmd := exec.Command("git", args...)
		cmd.Env = append(os.Environ(), "GIT_INDEX_FILE="+filepath.Join(dir, "index"))
		cmd.Stdin = bytes.NewReader(input)
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("prepare update policies: git %s: %w", args[0], err)
		}
		return out, nil
	}
	if _, err = run(nil, "read-tree", head); err != nil {
		return nil, err
	}
	if _, err = run(patch, "apply", "--cached", "-"); err != nil {
		return nil, err
	}
	entries, err := run(nil, "ls-files", "--stage", "-z", "--", "*.yaml", "*.yml")
	if err != nil {
		return nil, err
	}
	pending := maps.Clone(updates)
	for entry := range strings.SplitSeq(string(entries), "\x00") {
		if len(pending) == 0 || entry == "" {
			break
		}
		info, path, _ := strings.Cut(entry, "\t")
		fields := strings.Fields(info)
		if fields[0] != "100644" && fields[0] != "100755" {
			continue
		}
		data, err := run(nil, "cat-file", "blob", fields[1])
		if err != nil {
			return nil, err
		}
		updated, err := annotatePackages(data, pending)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if bytes.Equal(data, updated) {
			continue
		}
		hash, err := run(updated, "hash-object", "-w", "--stdin")
		if err != nil {
			return nil, err
		}
		if _, err = run(nil, "update-index", "--cacheinfo", fields[0], strings.TrimSpace(string(hash)), path); err != nil {
			return nil, err
		}
	}
	if len(pending) != 0 {
		return nil, errors.New("could not locate all selected packages")
	}
	return run(nil, "diff", "--cached", "--binary", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/", head)
}

func yamlField(node *yaml.Node, key string) *yaml.Node {
	for i := 0; i < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func yamlString(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}

func annotatePackages(data []byte, pending map[editor.ID]string) ([]byte, error) {
	var docs []yaml.Node
	if err := yaml.Load(data, &docs, yaml.WithAllDocuments()); err != nil {
		return nil, err
	}
	lines := bytes.SplitAfter(data, []byte("\n"))
	// Work backwards so line numbers for earlier documents remain valid.
	for i := len(docs) - 1; i >= 0; i-- {
		doc := &docs[i]
		var r map[string]any
		if err := doc.Load(&r); err != nil {
			return nil, err
		}
		key := editor.Resource(r).ID()
		name, ok := pending[key]
		if !ok {
			continue
		}
		meta := yamlField(doc.Content[0], "metadata")
		annotations := yamlField(meta, "annotations")
		if annotations == nil {
			annotations = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			meta.Content = append(meta.Content, yamlString("annotations"), annotations)
		}
		if annotations.Tag == "!!null" {
			annotations.Kind, annotations.Tag, annotations.Value = yaml.MappingNode, "!!map", ""
		}
		if annotations.Kind != yaml.MappingNode || yamlField(annotations, policy.Annotation) != nil {
			return nil, fmt.Errorf("cannot assign policy to Package/%s", key.Name)
		}
		annotations.Content = append(annotations.Content, yamlString(policy.Annotation), yamlString(name))
		start, end := 0, len(lines)
		opts := []yaml.Option{yaml.WithLineWidth(-1)}
		if i > 0 {
			start = doc.Line - 1
		}
		if i > 0 || doc.Line < doc.Content[0].Line || bytes.HasPrefix(data, []byte("---")) {
			opts = append(opts, yaml.WithExplicitStart())
		}
		if bytes.Contains(data, []byte("\r\n")) {
			opts = append(opts, yaml.WithLineBreak(yaml.LineBreakCRLN))
		}
		if i+1 < len(docs) {
			end = docs[i+1].Line - 1
		}
		updated, err := yaml.Dump(doc, opts...)
		if err != nil {
			return nil, err
		}
		// Check the round trip before accepting a rewrite of a user's Package.
		metadata := r["metadata"].(map[string]any)
		want, _ := metadata["annotations"].(map[string]any)
		if want == nil {
			want = map[string]any{}
			metadata["annotations"] = want
		}
		want[policy.Annotation] = name
		var got map[string]any
		if yaml.Load(updated, &got) != nil || !reflect.DeepEqual(got, r) {
			return nil, fmt.Errorf("cannot preserve Package/%s while adding policy", key.Name)
		}
		lines[start] = updated
		clear(lines[start+1 : end])
		delete(pending, key)
	}
	return bytes.Join(lines, nil), nil
}
