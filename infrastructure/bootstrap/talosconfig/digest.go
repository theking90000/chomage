package talosconfig

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

var (
	errDigest  = errors.New("invalid or ambiguous Talos machine configuration")
	configKind = regexp.MustCompile("^[A-Z][A-Za-z0-9]{0,62}$")
	configName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$")
)

// ConfigDigest hashes a raw Talos machine configuration stream. It ignores
// comments, map order and the order of distinct documents. Sequence order
// and every scalar's type and value are significant. This comparison helper
// does not validate the Talos schema or authenticate the source of a stream.
func ConfigDigest(raw []byte) ([32]byte, error) {
	docs, err := configDocuments(raw)
	if err != nil {
		return [32]byte{}, err
	}
	return digestDocuments(docs)
}

func digestDocuments(docs map[string]object) ([32]byte, error) {
	// Only string-keyed maps, sequences, strings, bools and decimal
	// integers reach this point. encoding/json sorts map keys recursively.
	b, err := json.Marshal(docs)
	defer clear(b)
	if err != nil {
		return [32]byte{}, errDigest
	}
	return sha256.Sum256(b), nil
}

func configDocuments(raw []byte) (map[string]object, error) {
	if len(raw) == 0 || len(raw) > limit || !utf8.Valid(raw) || bytes.ContainsAny(raw, "\x00\ufeff\u0085\u2028\u2029") {
		return nil, errDigest
	}
	// Reject directives and explicit end markers. The YAML decoder can
	// silently consume repeated end markers or stop at a NUL byte.
	for line := range bytes.Lines(raw) {
		if line[0] == '%' || bytes.HasPrefix(line, []byte("...")) ||
			bytes.Contains(bytes.TrimSuffix(line, []byte("\r\n")), []byte("\r")) {
			return nil, errDigest
		}
	}
	docs := make(map[string]object)
	d := yaml.NewDecoder(bytes.NewReader(raw))
	for {
		var n yaml.Node
		err := d.Decode(&n)
		if err == io.EOF && docs[""] != nil {
			return docs, nil
		}
		if err != nil || len(docs) >= 96 || n.Kind != yaml.DocumentNode || len(n.Content) != 1 || !plain(&n, 0) {
			return nil, errDigest
		}
		value, ok := configValue(n.Content[0])
		doc, isMap := value.(object)
		if !ok || !isMap || !validDocumentID(doc) {
			return nil, errDigest
		}
		id := documentID(doc)
		if docs[id] != nil {
			return nil, errDigest
		}
		docs[id] = doc
	}
}

func validDocumentID(doc object) bool {
	if _, legacy := doc["version"]; legacy {
		role := text(doc, "machine", "type")
		_, cluster := doc["cluster"].(object)
		return doc["version"] == "v1alpha1" && (role == "worker" || role == "controlplane") && cluster &&
			doc["apiVersion"] == nil && doc["kind"] == nil && doc["name"] == nil
	}
	return doc["apiVersion"] == "v1alpha1" && configKind.MatchString(text(doc, "kind")) &&
		(doc["name"] == nil || configName.MatchString(text(doc, "name")))
}

// Decode only the unambiguous scalar forms used by native generation.
// Validate keys before insertion to reject duplicates at any depth.
func configValue(n *yaml.Node) (any, bool) {
	switch n.Kind {
	case yaml.MappingNode:
		m := make(object, len(n.Content)/2)
		for i := 0; i < len(n.Content); i += 2 {
			key, ok := configString(n.Content[i])
			if !ok || key == "" || m[key] != nil {
				return nil, false
			}
			v, ok := configValue(n.Content[i+1])
			if !ok {
				return nil, false
			}
			m[key] = v
		}
		return m, true
	case yaml.SequenceNode:
		a := make([]any, len(n.Content))
		for i, child := range n.Content {
			v, ok := configValue(child)
			if !ok {
				return nil, false
			}
			a[i] = v
		}
		return a, true
	case yaml.ScalarNode:
		switch n.Tag {
		case "!!str":
			return configString(n)
		case "!!int":
			i, err := strconv.Atoi(n.Value)
			return i, err == nil && strconv.Itoa(i) == n.Value
		case "!!bool":
			return n.Value == "true", n.Value == "true" || n.Value == "false"
		}
	}
	return nil, false
}

func configString(n *yaml.Node) (string, bool) {
	if n.Kind != yaml.ScalarNode || n.Tag != "!!str" || !utf8.ValidString(n.Value) || strings.ContainsRune(n.Value, 0) {
		return "", false
	}
	if n.Style == 0 && len(n.Value) <= 3 {
		// Plain legacy YAML booleans can decode differently depending
		// on whether the receiving field has a concrete bool type.
		switch strings.ToLower(n.Value) {
		case "y", "n", "yes", "no", "on", "off":
			return "", false
		}
	}
	return n.Value, true
}
