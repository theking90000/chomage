package coreapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"filippo.io/age"
)

// Key contains a single binary age file encoded for a YAML scalar.
type Key struct {
	Type      string `yaml:"type"`
	Encrypted string `yaml:"encrypted"`
	DeliverTo string `yaml:"deliverTo,omitempty"`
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
		if k.DeliverTo != "" && (k.Type != "opaque" || !ApplicationName(k.DeliverTo) || k.DeliverTo == PlatformName) {
			return errors.New("only an opaque Key can request delivery to an ordinary Application")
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

// KeyDelivery is the nonsecret projection of a request. It carries no authority.
// Hash the canonical ciphertext, never low-entropy credential bytes.
type KeyDelivery struct{ Application, Revision string }

func (keys KeySet) Deliveries(apps map[string]Application) (map[string]KeyDelivery, error) {
	var selected map[string]KeyDelivery
	consumers := map[string]bool{}
	for name, k := range keys {
		if k.DeliverTo == "" {
			continue
		}
		app := apps[k.DeliverTo]
		if k.Type != "opaque" || !OpaqueKeyName(name) || !ApplicationName(k.DeliverTo) || k.DeliverTo == PlatformName || app.Namespace != IsolatedNamespace || !Digest(app.Digest) {
			return nil, errors.New("Key.deliverTo requires an opaque Key and a digest-pinned isolated Application")
		}
		if consumers[k.DeliverTo] {
			return nil, errors.New("only one opaque Key can select an Application")
		}
		consumers[k.DeliverTo] = true
		encrypted, err := k.Ciphertext()
		if err != nil {
			return nil, err
		}
		if selected == nil {
			selected = map[string]KeyDelivery{}
		}
		selected[name] = KeyDelivery{Application: k.DeliverTo, Revision: fmt.Sprintf("sha256:%x", sha256.Sum256(encrypted))}
	}
	return selected, nil
}
