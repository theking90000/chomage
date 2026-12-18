// Package recovery seals an instance's infrastructure credentials for offline
// recovery. The caller verifies cluster trust and Git provenance separately.
package recovery

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"

	"filippo.io/age"
)

const (
	// Limits are in bytes. Callers should cap reads before invoking this package.
	MaxFile       = 1 << 20
	MaxPayload    = 2 << 20
	MaxCiphertext = 4 << 20
	MaxIdentity   = 64 << 10
	maxPlaintext  = 3 << 20 // JSON and base64 expansion of MaxPayload.
	format        = "chomage/recovery/v1"
)

var (
	instanceName = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)
	errFiles     = errors.New("expected nonempty, bounded recovery credentials from the approved file list")
	errSeal      = errors.New("could not encrypt infrastructure credentials")
	errOpen      = errors.New("cannot recover this instance, verify the recovery secret and integrity of the checkout")
)

// Allowed is the entire set of credential basenames recognized by this
// format. Do not recover operator grants, machine installation documents or
// the master secret itself.
func Allowed(name string) bool {
	switch name {
	case "authority.json", "talosconfig", "kubeconfig", "talos-secrets.yaml", "sops.agekey",
		"flux", "flux.pub", "known_hosts", "git-writer", "git-writer.pub",
		"ssh", "ssh.pub", "ssh_known_hosts", "dashboard-writer", "dashboard-writer.pub",
		"wireguard.json":
		return true
	}
	return false
}

func validFiles(files map[string][]byte) bool {
	if len(files) == 0 {
		return false
	}
	left := MaxPayload
	for name, data := range files {
		if !Allowed(name) || len(data) == 0 || len(data) > MaxFile || len(data) > left {
			return false
		}
		left -= len(data)
	}
	return true
}

// The v1 encoding is the compact JSON emitted by encoding/json. Data is
// binary-safe. No archive filenames or extraction options are interpreted.
type envelope struct {
	Version  string            `json:"version"`
	Instance string            `json:"instance"`
	Files    map[string][]byte `json:"files"`
}

// Seal returns an age file for a single recovery secret. It never writes
// plaintext to the filesystem or incorporates input into error messages.
func Seal(name string, files map[string][]byte, recipient age.Recipient) ([]byte, error) {
	if !instanceName.MatchString(name) {
		return nil, errors.New("invalid recovery instance name")
	}
	if !validFiles(files) {
		return nil, errFiles
	}
	if !supportedRecipient(recipient) {
		return nil, errSeal
	}
	plain, err := json.Marshal(envelope{Version: format, Instance: name, Files: files})
	if err != nil {
		return nil, errSeal
	}
	defer clear(plain)
	return encrypt(plain, recipient)
}

func encrypt(plain []byte, recipient age.Recipient) ([]byte, error) {
	if len(plain) == 0 || len(plain) > maxPlaintext || !supportedRecipient(recipient) {
		return nil, errSeal
	}
	var ciphertext bytes.Buffer
	w, err := age.Encrypt(&ciphertext, recipient)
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

// Open authenticates the complete message, including the final age stream
// chunk, before parsing any credentials. It returns no files on failure.
func Open(name string, ciphertext []byte, identity age.Identity) (map[string][]byte, error) {
	if !instanceName.MatchString(name) || len(ciphertext) == 0 || len(ciphertext) > MaxCiphertext || !supportedIdentity(identity) {
		return nil, errOpen
	}
	plain, err := decrypt(ciphertext, identity)
	if err != nil {
		return nil, errOpen
	}
	defer clear(plain)
	return decodeEnvelope(name, plain)
}

func decrypt(ciphertext []byte, identity age.Identity) ([]byte, error) {
	if len(ciphertext) == 0 || len(ciphertext) > MaxCiphertext || !supportedIdentity(identity) {
		return nil, errOpen
	}
	r, err := age.Decrypt(bytes.NewReader(ciphertext), singleIdentity{identity})
	if err != nil {
		return nil, errOpen
	}
	plain, err := io.ReadAll(io.LimitReader(r, maxPlaintext+1))
	if err != nil || len(plain) == 0 || len(plain) > maxPlaintext {
		clear(plain)
		return nil, errOpen
	}
	return plain, nil
}

func decodeEnvelope(name string, plain []byte) (map[string][]byte, error) {
	var env envelope
	if json.Unmarshal(plain, &env) != nil || env.Version != format || env.Instance != name || !validFiles(env.Files) {
		return nil, errOpen
	}
	// Reject ambiguous maps, duplicate keys, unknown fields, aliases in field
	// spelling and trailing data, even in a valid age envelope.
	encoded, err := json.Marshal(env)
	defer clear(encoded)
	if err != nil || !bytes.Equal(encoded, plain) {
		return nil, errOpen
	}
	return env.Files, nil
}
