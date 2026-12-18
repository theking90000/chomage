package recovery

import (
	"bytes"
	"encoding/pem"
	"errors"
	"reflect"
	"strconv"
	"unicode/utf8"

	"filippo.io/age"
	"filippo.io/age/agessh"
)

const (
	MinPassphrase = 16   // Unicode code points after trimming surrounding whitespace for the length check.
	MaxPassphrase = 4096 // Bytes, including spaces.
	scryptLogN    = 18
)

var errIdentity = errors.New("expected one private age identity or an unencrypted OpenSSH Ed25519 key")

// GenerateKey returns a text identity suitable for offline custody and the
// matching public age recipient. The private key must never be staged in Git.
func GenerateKey() ([]byte, age.Recipient, error) {
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		return nil, nil, errors.New("could not generate recovery key")
	}
	return []byte(id.String() + "\n"), id.Recipient(), nil
}

// Identity parses a single non-interactive local identity. Never resolve
// plugins, SSH agents, external commands or ambient key directories.
func Identity(data []byte) (age.Identity, error) {
	if len(data) == 0 || len(data) > MaxIdentity {
		return nil, errIdentity
	}
	if bytes.HasPrefix(data, []byte("-----BEGIN OPENSSH PRIVATE KEY-----")) {
		block, rest := pem.Decode(data)
		if block == nil || block.Type != "OPENSSH PRIVATE KEY" || len(bytes.TrimSpace(rest)) != 0 || bytes.Count(data, []byte("-----BEGIN ")) != 1 {
			return nil, errIdentity
		}
		id, err := agessh.ParseIdentity(data)
		if _, ok := id.(*agessh.Ed25519Identity); err != nil || !ok {
			return nil, errIdentity
		}
		return id, nil
	}
	ids, err := age.ParseIdentities(bytes.NewReader(data))
	if err != nil || len(ids) != 1 || !supportedIdentity(ids[0]) {
		return nil, errIdentity
	}
	return ids[0], nil
}

// Recipient returns the public half of a supported key identity for resealing.
// Use Passphrase for symmetric recovery.
func Recipient(identity age.Identity) (age.Recipient, error) {
	if !supportedIdentity(identity) {
		return nil, errIdentity
	}
	switch id := identity.(type) {
	case *age.HybridIdentity:
		return id.Recipient(), nil
	case *age.X25519Identity:
		return id.Recipient(), nil
	case *agessh.Ed25519Identity:
		return id.Recipient(), nil
	}
	return nil, errIdentity
}

// Passphrase uses the age scrypt profile. Secret bytes are used verbatim.
// Read them from a private terminal or file descriptor, never a CLI argument.
func Passphrase(pass []byte) (age.Recipient, age.Identity, error) {
	if len(pass) > MaxPassphrase || !utf8.Valid(pass) || bytes.ContainsAny(pass, "\x00\r\n") || utf8.RuneCount(bytes.TrimSpace(pass)) < MinPassphrase {
		return nil, nil, errors.New("use a long, unique passphrase of at least 16 characters, up to 4096 UTF-8 bytes on one line")
	}
	r, err := age.NewScryptRecipient(string(pass))
	if err != nil {
		return nil, nil, errIdentity
	}
	id, err := age.NewScryptIdentity(string(pass))
	if err != nil {
		return nil, nil, errIdentity
	}
	r.SetWorkFactor(scryptLogN)
	id.SetMaxWorkFactor(scryptLogN)
	return passphraseRecipient{r, r}, id, nil
}

// Restrict SealKeys to scrypt recipients built by Passphrase. Exposing a tunable
// work factor would let callers create weak or unreadable recovery files.
type passphraseRecipient struct {
	age.Recipient
	age.RecipientWithLabels
}

// Zero-valued keys have no underlying key material and can panic inside
// age. Call only for the concrete pointer types listed below.
func initialized(key any) bool {
	v := reflect.ValueOf(key)
	return !v.IsNil() && !v.Elem().IsZero()
}

func supportedRecipient(r age.Recipient) bool {
	switch v := r.(type) {
	case *age.HybridRecipient, *age.X25519Recipient, *agessh.Ed25519Recipient:
		return initialized(v)
	case passphraseRecipient:
		return v.Recipient != nil && v.RecipientWithLabels != nil
	}
	return false
}

func supportedIdentity(identity age.Identity) bool {
	switch v := identity.(type) {
	case *age.HybridIdentity, *age.X25519Identity, *agessh.Ed25519Identity, *age.ScryptIdentity:
		return initialized(v)
	}
	return false
}

// A checkout is untrusted until authenticated. Bound the total number of
// attempted unwraps as well as the scrypt cost before calling the age library.
type singleIdentity struct{ age.Identity }

func (s singleIdentity) Unwrap(stanzas []*age.Stanza) ([]byte, error) {
	if len(stanzas) != 1 || stanzas[0] == nil {
		return nil, errOpen
	}
	entry := stanzas[0]
	if entry.Type == "scrypt" && (len(entry.Args) != 2 || entry.Args[1] != strconv.Itoa(scryptLogN)) {
		return nil, errOpen
	}
	return s.Identity.Unwrap(stanzas)
}
