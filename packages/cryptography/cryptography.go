// Package cryptography encrypts and decrypts complete values with age.
package cryptography

import (
	"bytes"
	"errors"
	"io"
	"slices"

	"filippo.io/age"
)

const (
	maxPlaintext  = 128 << 10
	maxCiphertext = 256 << 10
)

// Encrypt returns a binary age file readable by each recipient.
func Encrypt(data []byte, recipients ...age.Recipient) ([]byte, error) {
	if len(data) > maxPlaintext || slices.Contains(recipients, nil) {
		return nil, errors.New("invalid encryption input")
	}
	r, err := age.EncryptReader(bytes.NewReader(data), recipients...)
	if err != nil {
		return nil, errors.New("cannot encrypt for the supplied age recipients")
	}
	return read(r, maxCiphertext)
}

// ErrNoMatchingIdentity means none of the supplied keys matches a recipient.
var ErrNoMatchingIdentity = errors.New("no matching age identity")

// Decrypt returns plaintext only after reading the entire age file.
func Decrypt(data []byte, identities ...age.Identity) ([]byte, error) {
	if len(data) > maxCiphertext || slices.Contains(identities, nil) {
		return nil, errors.New("invalid decryption input")
	}
	r, err := age.Decrypt(bytes.NewReader(data), identities...)
	if err != nil {
		var unmatched *age.NoIdentityMatchError
		if errors.As(err, &unmatched) {
			return nil, ErrNoMatchingIdentity
		}
		return nil, errors.New("cannot decrypt with the supplied age identities")
	}
	return read(r, maxPlaintext)
}

func read(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || int64(len(data)) > limit {
		clear(data)
		return nil, errors.New("invalid or oversized age stream")
	}
	return data, nil
}
