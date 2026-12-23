package coreapi

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"

	"filippo.io/age"
)

// Key contains a single binary age file encoded for a YAML scalar.
type Key struct {
	Type      string `yaml:"type"`
	Encrypted string `yaml:"encrypted"`
}
type KeySet map[string]Key

var ErrKey = errors.New("expected a Key type and base64-encoded age ciphertext")

// Keep opaque names distinct from fixed platform roles, including the
// optional Git writer. Other Key types retain their existing naming rules.
func OpaqueKeyName(name string) bool {
	return Name(name) && strings.HasPrefix(name, "opaque-")
}

func (k Key) Ciphertext() ([]byte, error) {
	if len(k.Encrypted) > base64.StdEncoding.EncodedLen(4<<20) {
		return nil, ErrKey
	}
	b, err := base64.StdEncoding.Strict().DecodeString(k.Encrypted)
	if err != nil || len(b) > 4<<20 || base64.StdEncoding.EncodeToString(b) != k.Encrypted {
		return nil, ErrKey
	}
	h, err := age.ExtractHeader(bytes.NewReader(b))
	if err != nil || len(b) <= len(h)+32 || !bytes.HasPrefix(b, h) {
		return nil, ErrKey
	}
	return b, nil
}

func (keys KeySet) Validate() error {
	if len(keys) == 0 {
		return nil
	}
	if keys["master"].Type != "age" || keys["operator"].Type != "age" || keys["machine"].Type != "ssh" {
		return errors.New("Key resources require master and operator age identities and a machine SSH key")
	}
	for name, k := range keys {
		if !Name(name) {
			return ErrKey
		}
		switch k.Type {
		case "age":
			if name != "master" && name != "operator" {
				return ErrKey
			}
		case "opaque":
			if !OpaqueKeyName(name) {
				return errors.New("an opaque Key name must start with opaque-")
			}
		case "registry", "ssh", "known-hosts", "wireguard", "talos":
		default:
			return ErrKey
		}
		if _, err := k.Ciphertext(); err != nil {
			return err
		}
	}
	return nil
}
