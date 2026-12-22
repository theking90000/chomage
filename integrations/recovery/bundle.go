// Package recovery seals an instance's infrastructure credentials for offline
// recovery. The caller verifies cluster trust and Git provenance separately.
package recovery

import (
	"bytes"
	"errors"
	"io"

	"filippo.io/age"
)

const (
	// Limits are in bytes. Callers should cap reads before invoking this package.
	MaxFile       = 1 << 20
	MaxPayload    = 2 << 20
	MaxCiphertext = 4 << 20
)

var (
	errFiles = errors.New("expected bounded public SSH files")
	errSeal  = errors.New("could not encrypt infrastructure credentials")
	errOpen  = errors.New("cannot recover this instance, verify the recovery secret and integrity of the checkout")
)

func validFiles(files map[string][]byte) bool {
	if len(files) == 0 {
		return false
	}
	left := MaxPayload
	for name, data := range files {
		switch name {
		case "known_hosts", "git-reader.pub", "git-bootstrap.pub":
		default:
			return false
		}
		if len(data) == 0 || len(data) > MaxFile || len(data) > left {
			return false
		}
		left -= len(data)
	}
	return true
}

func Encrypt(plain []byte, recipients ...age.Recipient) ([]byte, error) {
	if len(plain) == 0 || len(plain) > MaxFile || len(recipients) < 1 || len(recipients) > 2 {
		return nil, errSeal
	}
	var ciphertext bytes.Buffer
	w, err := age.Encrypt(&ciphertext, recipients...)
	if err != nil {
		return nil, errSeal
	}
	if _, err = w.Write(plain); err != nil {
		return nil, errSeal
	}
	if err = w.Close(); err != nil || ciphertext.Len() > MaxCiphertext {
		return nil, errSeal
	}
	return ciphertext.Bytes(), nil
}

// Consume the entire age stream, including its final authenticated chunk.
func Decrypt(ciphertext []byte, identity age.Identity, recipients int) ([]byte, error) {
	if len(ciphertext) == 0 || len(ciphertext) > MaxCiphertext || identity == nil || recipients < 1 || recipients > 2 {
		return nil, errOpen
	}
	r, err := age.Decrypt(bytes.NewReader(ciphertext), scopedIdentity{identity, recipients})
	if err != nil {
		return nil, errOpen
	}
	plain, err := io.ReadAll(io.LimitReader(r, MaxFile+1))
	if err != nil || len(plain) == 0 || len(plain) > MaxFile {
		clear(plain)
		return nil, errOpen
	}
	return plain, nil
}
