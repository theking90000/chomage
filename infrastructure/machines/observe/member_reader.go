package observe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

// Reject ambiguous identity evidence before encoding/json can merge
// duplicate fields or replace an earlier array of nodes or peers.
type memberReader struct {
	reader
	lostConnection bool
}

func (r *memberReader) talos(ctx context.Context, address string, args ...string) ([]byte, error) {
	b, err := r.reader.talos(ctx, address, args...)
	if err != nil {
		r.lostConnection = errors.Is(err, ErrRead)
		return nil, err
	}
	if (args[0] == "get" || args[0] == "version") && !uniqueFields(b) {
		return nil, errShape
	}
	return b, nil
}

func (r *memberReader) kube(ctx context.Context, path string) ([]byte, error) {
	b, err := r.reader.kube(ctx, path)
	if err == nil && (path == "/api/v1/nodes" || path == "/api/v1/namespaces/kube-system" || path == "/version") && !uniqueFields(b) {
		return nil, errShape
	}
	return b, err
}

// The ordinary decoders still check the expected shape and document
// count. Talos streams successive objects while Kubernetes sends one.
func uniqueFields(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value func(int) bool
	value = func(depth int) bool {
		token, err := d.Token()
		if err != nil || depth > 64 {
			return false
		}
		if token != json.Delim('{') && token != json.Delim('[') {
			return true
		}
		keys := map[string]bool{}
		for d.More() {
			if token == json.Delim('{') {
				key, err := d.Token()
				name, ok := key.(string)
				name = strings.ToLower(name)
				if err != nil || !ok || keys[name] {
					return false
				}
				keys[name] = true
			}
			if !value(depth + 1) {
				return false
			}
		}
		_, err = d.Token()
		return err == nil
	}
	for d.More() {
		if !value(0) {
			return false
		}
	}
	return true
}
