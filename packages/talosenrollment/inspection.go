package talosenrollment

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"time"

	"github.com/theking90000/chomage/packages/talosenrollment/internal/debian"
)

func (t *target) attempt(f debian.Facts, installHash [32]byte) *attempt {
	return &attempt{request: t.request, machineRev: t.machineRev, networkRevision: t.node.Revision, accessFrom: t.accessFrom,
		facts: f, baseHash: sha256.Sum256(t.config), installHash: installHash, expires: time.Now().Add(10 * time.Minute)}
}

// Carry inspection evidence in the GRUB image, never permission to erase.
// Only the holder of the declared provisioning key can open it. Inventory
// UIDs and publication revisions are local to one invocation.
type inspection struct {
	Facts       debian.Facts
	InstallHash [32]byte
}

func (t *target) inspectionCipher(key [32]byte) (cipher.AEAD, []byte, error) {
	derived, err := hkdf.Key(sha256.New, key[:], nil, "chomage-grub-inspection-v1", 32)
	if err != nil {
		return nil, nil, err
	}
	defer clear(derived)
	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, nil, err
	}
	box, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, nil, err
	}
	binding, err := json.Marshal([]any{"chomage-grub-v1", t.name, t.spec, t.provisioning, t.accessFrom, t.from.PublicKey, t.node.PublicKey})
	return box, binding, err
}

func (t *target) sealInspection(key [32]byte, a *attempt) ([]byte, error) {
	box, binding, err := t.inspectionCipher(key)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(inspection{a.facts, a.installHash})
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	return box.Seal(nil, nil, raw, binding), nil
}

func (t *target) recoverInspection(ctx context.Context, info string) (*attempt, error) {
	key, err := t.sshKey(ctx)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	box, binding, err := t.inspectionCipher(sha256.Sum256(key))
	if err != nil {
		return nil, err
	}
	data, err := base64.StdEncoding.DecodeString(info)
	if err != nil || len(data) == 0 {
		return nil, blocked("missing GRUB inspection evidence")
	}
	raw, err := box.Open(nil, nil, data, binding)
	if err != nil {
		return nil, blocked("GRUB inspection does not match the current enrollment or provisioning key")
	}
	defer clear(raw)
	var record inspection
	if json.Unmarshal(raw, &record) != nil {
		return nil, blocked("invalid GRUB inspection evidence")
	}
	return t.attempt(record.Facts, record.InstallHash), nil
}
