package recovery

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"strings"
	"testing"

	"filippo.io/age"
	"golang.org/x/crypto/ssh"
)

func TestIdentityTypes(t *testing.T) {
	hybrid, _, err := GenerateKey()
	must(t, err)
	id, err := Identity(hybrid)
	must(t, err)
	if _, ok := id.(*age.HybridIdentity); !ok {
		t.Fatal("new recovery identities must use hybrid age keys")
	}
	x, err := age.GenerateX25519Identity()
	must(t, err)
	_, sshPrivate, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	sshBlock, err := ssh.MarshalPrivateKey(sshPrivate, "synthetic")
	must(t, err)
	sshKey := pem.EncodeToMemory(sshBlock)
	locked, err := ssh.MarshalPrivateKeyWithPassphrase(sshPrivate, "synthetic", []byte(sentinel))
	must(t, err)
	for kind, key := range map[string][]byte{
		"hybrid":  append([]byte("# offline identity\n\n"), hybrid...),
		"x25519":  []byte(x.String() + "\r\n"),
		"ed25519": sshKey,
	} {
		t.Run(kind, func(t *testing.T) {
			id, err := Identity(key)
			must(t, err)
			r, err := Recipient(id)
			must(t, err)
			b, err := (*Vault)(nil).SealKeys("test-lab", testFiles(), r)
			must(t, err)
			files, _, err := OpenKeys("test-lab", b, id)
			must(t, err)
			if string(files["sops.agekey"]) != sentinel {
				t.Fatal("unreadable credential after recovery")
			}
		})
	}
	for _, data := range [][]byte{
		nil, []byte(sentinel), []byte("# no keys\n"), []byte(x.Recipient().String()),
		bytes.Repeat(hybrid, 2), bytes.Repeat(sshKey, 2), append(bytes.Clone(sshKey), hybrid...),
		append(bytes.Clone(sshKey), []byte(sentinel)...), sshKey[:100], pem.EncodeToMemory(locked), make([]byte, MaxIdentity+1),
	} {
		if id, err := Identity(data); id != nil || !errors.Is(err, errIdentity) {
			t.Fatal("invalid or multiple identities accepted")
		}
	}
	if r, err := Recipient((*age.HybridIdentity)(nil)); r != nil || err == nil {
		t.Fatal("accepted nil identity")
	}
	if r, err := Recipient(new(age.HybridIdentity)); r != nil || err == nil {
		t.Fatal("accepted uninitialized identity")
	}
}

func TestPassphrasePolicy(t *testing.T) {
	for _, pass := range [][]byte{
		nil, []byte("too short"), []byte(strings.Repeat("x", MaxPassphrase+1)),
		[]byte(strings.Repeat(" ", MinPassphrase+2)), []byte("  " + strings.Repeat("x", MinPassphrase-1) + "  "),
		[]byte(strings.Repeat("🔑", MinPassphrase-1)), []byte(sentinel + "\x00"),
		[]byte(sentinel + "\r"), []byte(sentinel + "\n"), []byte(sentinel + "\xff"),
	} {
		r, id, err := Passphrase(pass)
		if r != nil || id != nil || err == nil || strings.Contains(err.Error(), sentinel) {
			t.Fatal("invalid passphrase accepted or exposed in an error")
		}
	}
	for _, pass := range []string{strings.Repeat("x", MaxPassphrase), strings.Repeat("🔑", MinPassphrase), sentinel} {
		r, id, err := Passphrase([]byte(pass))
		must(t, err)
		if !supportedRecipient(r) || !supportedIdentity(id) {
			t.Fatal("unsupported passphrase key")
		}
		if public, err := Recipient(id); public != nil || err == nil {
			t.Fatal("symmetric identity has no public key")
		}
	}
	weak, err := age.NewScryptRecipient("weak")
	must(t, err)
	weak.SetWorkFactor(1)
	if b, err := (*Vault)(nil).SealKeys("lab", testFiles(), weak); b != nil || !errors.Is(err, errSeal) {
		t.Fatal("accepted scrypt recipient outside the fixed passphrase profile")
	}
}

type neverUnwrap struct{}

func (neverUnwrap) Unwrap([]*age.Stanza) ([]byte, error) {
	panic("unexpected key derivation attempt")
}

func TestRejectUnexpectedScryptCostBeforeUnwrapping(t *testing.T) {
	guard := singleIdentity{neverUnwrap{}}
	for _, stanzas := range [][]*age.Stanza{
		nil, {nil}, {{Type: "scrypt"}}, {{Type: "scrypt", Args: []string{"salt", "1"}}},
		{{Type: "scrypt", Args: []string{"salt", "018"}}},
		{{Type: "scrypt", Args: []string{"salt", "30"}}},
		{{Type: "scrypt", Args: []string{"salt", "18"}}, {Type: "scrypt", Args: []string{"salt", "18"}}},
	} {
		if _, err := guard.Unwrap(stanzas); !errors.Is(err, errOpen) {
			t.Fatal("unexpected work factor accepted")
		}
	}
}

func TestPassphraseRecovery(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping three full-cost scrypt operations in short mode")
	}
	r, _, err := Passphrase([]byte(" " + sentinel))
	must(t, err)
	recipient, old := keyPair(t)
	initial, err := (*Vault)(nil).SealKeys("lab", testFiles(), recipient)
	must(t, err)
	opened, vault, err := OpenKeys("lab", initial, old)
	must(t, err)
	b, err := vault.SealKeys("lab", opened, r)
	must(t, err)
	if !bytes.Equal(initial["sops"], b["sops"]) || bytes.Equal(initial[recoveryKey], b[recoveryKey]) {
		t.Fatal("password conversion should change only the recovery Key")
	}
	mustRefuse(t, "lab", b, old)
	_, wrong, err := Passphrase([]byte(sentinel))
	must(t, err)
	mustRefuse(t, "lab", b, wrong)
	_, good, err := Passphrase([]byte(" " + sentinel))
	must(t, err)
	files, _, err := OpenKeys("lab", b, good)
	must(t, err)
	if string(files["sops.agekey"]) != sentinel {
		t.Fatal("passphrase recovery changed the credential")
	}
}
