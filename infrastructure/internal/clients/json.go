package clients

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"
)

// encoding/json otherwise accepts duplicate object keys (even differing
// only in case) and silently merges fields in the typed destination.
func unique(d *json.Decoder, depth int) bool {
	if depth > 48 {
		return false
	}
	t, err := d.Token()
	if err != nil {
		return false
	}
	if t != json.Delim('{') && t != json.Delim('[') {
		return true
	}
	seen := map[string]bool{}
	for d.More() {
		if t == json.Delim('{') {
			raw, err := d.Token()
			k, ok := raw.(string)
			k = strings.ToLower(k)
			if err != nil || !ok || seen[k] {
				return false
			}
			seen[k] = true
		}
		if !unique(d, depth+1) {
			return false
		}
	}
	_, err = d.Token()
	return err == nil
}

// UniqueStream rejects duplicate fields throughout a stream of JSON
// resources. The consuming decoder still checks record count and shape.
func UniqueStream(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	for d.More() {
		if !unique(d, 0) {
			return false
		}
	}
	_, err := d.Token()
	return err == io.EOF
}

// Decode requires exactly one JSON value with no ambiguous field names.
func Decode(data []byte, out any) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	return utf8.Valid(data) && unique(d, 0) && json.Unmarshal(data, out) == nil
}

// Resources parses a stream of COSI resource documents. Match
// the node, namespace, type, lifecycle and unique object ID on every record.
func Resources[T any](b []byte, node, ns, kind string) (map[string]T, bool) {
	return decodeResources(b, node, ns, kind, func(spec T, _ string) T { return spec })
}

// Versioned keeps a COSI resource's update version with its spec.
type Versioned[T any] struct {
	Spec    T
	Version string
}

func VersionedResources[T any](b []byte, node, ns, kind string) (map[string]Versioned[T], bool) {
	return decodeResources(b, node, ns, kind, func(spec T, version string) Versioned[T] {
		return Versioned[T]{Spec: spec, Version: version}
	})
}

func decodeResources[T, V any](b []byte, node, ns, kind string, value func(T, string) V) (map[string]V, bool) {
	d := json.NewDecoder(bytes.NewReader(b))
	out := make(map[string]V)
	for {
		var raw json.RawMessage
		err := d.Decode(&raw)
		if err == io.EOF {
			return out, true
		}
		var r struct {
			Node     string
			Metadata struct{ Namespace, Type, Phase, ID, Version string }
			Spec     *T
		}
		valid := err == nil && len(out) < 2048 && Decode(raw, &r)
		clear(raw)
		if !valid || r.Node != node ||
			r.Metadata.Namespace != ns || r.Metadata.Type != kind || r.Metadata.ID == "" ||
			r.Metadata.Phase != "running" || r.Spec == nil {
			return nil, false
		}
		if _, ok := out[r.Metadata.ID]; ok {
			return nil, false
		}
		out[r.Metadata.ID] = value(*r.Spec, r.Metadata.Version)
	}
}
