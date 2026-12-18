// Package recovery seals an instance's infrastructure credentials for offline
// recovery. The caller verifies cluster trust and Git provenance separately.
package recovery

import (
	"bytes"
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

// Consume the entire age stream, including its final authenticated chunk.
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
