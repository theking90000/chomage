package profile

import (
	"bytes"
	"errors"

	"github.com/theking90000/chomage/applications/core/api"
)

const MaxOpaqueBytes = 64 << 10

// Keep the purpose and identity inside the authenticated age stream. None
// of the identity fields can contain NUL. The payload can contain any byte.
func (s *Session) opaqueHeader(name string) []byte {
	return []byte("chomage.dev/Key\x00opaque/v1\x00" + s.desired.Cluster.Name + "\x00" + s.desired.GitOps.Repository + "\x00" + name + "\x00")
}

// openOpaque only accepts the named Key from this session. The caller must
// clear the returned bytes after use.
func (s *Session) openOpaque(name string) ([]byte, error) {
	k := s.ring[name]
	if s.master == nil || k.Type != "opaque" || !coreapi.OpaqueKeyName(name) {
		return nil, errOwner
	}
	raw, err := decrypt(k, s.master, 1)
	if err != nil {
		return nil, errOwner
	}
	value, ok := bytes.CutPrefix(raw, s.opaqueHeader(name))
	if !ok || len(value) == 0 || len(value) > MaxOpaqueBytes {
		clear(raw)
		return nil, errOwner
	}
	return value, nil
}

// SealOpaque is for an explicit CLI edit. Reusing the same bytes must not
// create another revision of an existing credential.
func (s *Session) SealOpaque(name string, value []byte) (coreapi.Key, error) {
	if s.master == nil || !coreapi.OpaqueKeyName(name) {
		return coreapi.Key{}, errOwner
	}
	if len(value) == 0 || len(value) > MaxOpaqueBytes {
		return coreapi.Key{}, errors.New("expected 1 to 65536 credential bytes")
	}
	if key, exists := s.ring[name]; exists {
		old, err := s.openOpaque(name)
		if err != nil {
			return coreapi.Key{}, err
		}
		same := bytes.Equal(old, value)
		clear(old)
		if same {
			return key, nil
		}
	}
	raw := append(s.opaqueHeader(name), value...)
	defer clear(raw)
	k, err := seal("opaque", raw, s.master.Recipient())
	k.DeliverTo = s.ring[name].DeliverTo
	return k, err
}

// ProjectOpaque opens exactly the requested revision for the bootstrap
// consumer after rechecking the checkout and all encrypted Keys. It never
// accepts ciphertext from the cluster or hands out a decryption identity.
func (s *Session) ProjectOpaque(root, name string, request coreapi.KeyDelivery, consume func([]byte) error) error {
	if s.desired == nil || request.Application == "" || request != s.desired.KeyDeliveries[name] || s.ring[name].DeliverTo != request.Application || s.Verify(root, *s.desired) != nil {
		return errOwner
	}
	raw, err := s.openOpaque(name)
	if err != nil {
		return err
	}
	defer clear(raw)
	return consume(raw)
}
