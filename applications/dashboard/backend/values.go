package main

import (
	"bytes"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/distribution"
	"go.yaml.in/yaml/v3"
)

// Admission is independent of the application catalog. Values outside this
// small public vocabulary stay in Git. Neither manifests nor their annotations
// are exposed as editable documents.
var (
	registryPath = regexp.MustCompile("^[a-z0-9][a-z0-9.-]*(:[1-9][0-9]{0,4})?(/[a-z0-9][a-z0-9._-]*)+$")
	quantity     = regexp.MustCompile("^([1-9][0-9]{0,8})(m|Ki|Mi|Gi)?$")
	simpleKey    = regexp.MustCompile("^[A-Za-z][A-Za-z0-9-]*$")
)

// Only one public declaration can be viewed or submitted at a time.
type document struct {
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	fixed    map[string]string
	copyable bool
}

func coreVersion(kind, version string) bool {
	return version != "" && distribution.Catalog().Lookup(catalog.GroupKind{Group: coreapi.Group, Kind: kind}).APIVersion() == version
}

func publicDocuments(data []byte) ([]document, bool) {
	if !publicText(data) {
		return nil, false
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var docs []document
	for {
		var obj resources.Document
		err := decoder.Decode(&obj)
		if err == io.EOF {
			return docs, len(docs) > 0
		}
		if err != nil || len(docs) > 0 || !coreVersion(obj.Kind, obj.APIVersion) || !coreapi.Name(obj.Metadata.Name) || obj.Spec.Kind != yaml.MappingNode {
			return nil, false
		}
		doc := document{Kind: obj.Kind, Name: obj.Metadata.Name}
		switch obj.Kind {
		case "Registry", "Cluster", "Machine", "RetiredMachine":
			// The editor validates the complete declaration.
		case "Application":
			spec := &obj.Spec
			doc.fixed = map[string]string{}
			doc.copyable = doc.Name != coreapi.PlatformName
			seen := map[string]bool{}
			for i := 0; i < len(spec.Content); i += 2 {
				k, v := spec.Content[i].Value, spec.Content[i+1]
				if seen[k] {
					return nil, false
				}
				seen[k] = true
				switch k {
				case "namespace":
					if v.Tag != "!!str" || !coreapi.ValidNamespace(v.Value) || v.Value == coreapi.IsolatedNamespace {
						return nil, false
					}
					doc.fixed["spec.namespace"] = v.Value
				case "package":
					var pkg coreapi.Package
					if v.Kind != yaml.MappingNode || len(v.Content) != 4 || v.Decode(&pkg) != nil || !pkg.Valid() {
						return nil, false
					}
					doc.fixed["spec.package.registry"] = pkg.Registry
					doc.fixed["spec.package.name"] = pkg.Name
				case "version", "digest":
					if v.Kind != yaml.ScalarNode || v.Tag != "!!str" {
						return nil, false
					}
					doc.fixed["spec."+k] = v.Value
				case "values":
					values, ok := publicValues(v)
					if !ok {
						return nil, false
					}
					for key, value := range values {
						if key == "image.pullSecrets" {
							doc.copyable = false
						}
						doc.fixed[key] = value
					}
				default:
					return nil, false
				}
			}
		default:
			return nil, false
		}
		docs = append(docs, doc)
	}
}

func amount(value string, cpu bool) (int64, bool) {
	m := quantity.FindStringSubmatch(value)
	if m == nil {
		return 0, false
	}
	n, _ := strconv.ParseInt(m[1], 10, 64)
	switch m[2] {
	case "m":
		return n, cpu
	case "":
		return n * 1000, cpu
	case "Ki":
		return n, !cpu
	case "Mi":
		return n << 10, !cpu
	default:
		return n << 20, !cpu
	}
}

// The returned map binds both the field set and the protected values.
// Only an existing mutable scalar may change, never its surrounding shape.
func publicValues(doc *yaml.Node) (map[string]string, bool) {
	if doc.Kind != yaml.MappingNode {
		return nil, false
	}
	fixed := map[string]string{}
	resources := map[string]int64{}
	var visit func(*yaml.Node, string) bool
	visit = func(node *yaml.Node, key string) bool {
		if len(key) > 128 || node.Anchor != "" || node.Alias != nil || node.Style&yaml.TaggedStyle != 0 || sensitive.MatchString(node.Value) {
			return false
		}
		if node.Kind == yaml.MappingNode {
			if len(node.Content) == 0 && key != "" {
				return false
			}
			seen := map[string]bool{}
			for i := 0; i < len(node.Content); i += 2 {
				name := node.Content[i].Value
				if seen[name] || node.Content[i].Tag != "!!str" || !simpleKey.MatchString(name) {
					return false
				}
				seen[name] = true
				if key != "" {
					name = key + "." + name
				}
				if !visit(node.Content[i+1], name) {
					return false
				}
			}
			return true
		}
		if node.Kind == yaml.SequenceNode && key == "image.pullSecrets" {
			var names []string
			for _, entry := range node.Content {
				if entry.Tag != "!!str" || !coreapi.Name(entry.Value) {
					return false
				}
				names = append(names, entry.Value)
			}
			fixed[key] = strings.Join(names, ",")
			return true
		}
		if node.Kind != yaml.ScalarNode {
			return false
		}
		value := node.Value
		fixed[key] = node.Tag + ":" + value
		switch key {
		case "tolerateControlPlane":
			return node.Tag == "!!bool"
		case "image.repository":
			return registryPath.MatchString(value) && !strings.Contains(value, "..")
		}
		fixed[key] = node.Tag
		switch key {
		case "message":
			return node.Tag == "!!str" && len(value) <= 200 && strings.IndexFunc(value, unicode.IsControl) < 0 && !sensitive.MatchString(value)
		case "machine":
			return node.Tag == "!!str" && (value == "" || coreapi.Name(value))
		case "image":
			repo, digest, _ := strings.Cut(value, "@")
			fixed[key] = repo
			return registryPath.MatchString(repo) && !strings.Contains(repo, "..") && coreapi.Digest(digest)
		case "image.digest":
			return coreapi.Digest(value)
		case "image.tag", "image.version":
			return coreapi.Version("v" + strings.TrimPrefix(value, "v"))
		case "replicas", "replicaCount":
			if node.Tag != "!!int" || len(value) > 5 {
				return false
			}
			n, err := strconv.ParseUint(value, 10, 16)
			return err == nil && strconv.FormatUint(n, 10) == value
		case "scratchSize", "resources.requests.cpu", "resources.limits.cpu", "resources.requests.memory", "resources.limits.memory", "resources.requests.ephemeral-storage", "resources.limits.ephemeral-storage":
			n, ok := amount(value, strings.HasSuffix(key, ".cpu"))
			resources[key] = n
			return ok
		}
		return false
	}
	if !visit(doc, "") {
		return nil, false
	}
	if fixed["image.repository"] != "" || fixed["image.tag"] != "" || fixed["image.version"] != "" || fixed["image.digest"] != "" {
		if fixed["image.repository"] == "" || fixed["image.digest"] == "" {
			return nil, false
		}
	}
	for _, name := range []string{"cpu", "memory", "ephemeral-storage"} {
		limit := resources["resources.limits."+name]
		if limit != 0 && resources["resources.requests."+name] > limit {
			return nil, false
		}
	}
	if limit := resources["resources.limits.ephemeral-storage"]; limit != 0 && resources["scratchSize"] > limit {
		return nil, false
	}
	return fixed, true
}
