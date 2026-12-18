package recovery

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"

	"filippo.io/age"
)

const sentinel = "synthetic-credential-for-isolated-recovery-tests"

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func keyPair(t testing.TB) (age.Recipient, age.Identity) {
	t.Helper()
	key, r, err := GenerateKey()
	must(t, err)
	id, err := Identity(key)
	must(t, err)
	return r, id
}

func encryptRaw(t testing.TB, plain []byte, recipients ...age.Recipient) []byte {
	t.Helper()
	var dst bytes.Buffer
	w, err := age.Encrypt(&dst, recipients...)
	must(t, err)
	_, err = w.Write(plain)
	must(t, err)
	must(t, w.Close())
	return dst.Bytes()
}

func testFiles() map[string][]byte {
	return map[string][]byte{"authority.json": []byte("pins"), "sops.agekey": []byte(sentinel)}
}

func mustRefuse(t *testing.T, name string, b map[string][]byte, id age.Identity) {
	t.Helper()
	files, vault, err := OpenKeys(name, b, id)
	if files != nil || vault != nil || !errors.Is(err, errOpen) {
		t.Fatal("expected a generic error and no recovered files or vault")
	}
}

func TestSealAllCredentials(t *testing.T) {
	files := testFiles()
	for _, name := range []string{
		"talosconfig", "kubeconfig", "flux", "flux.pub", "known_hosts", "git-writer", "git-writer.pub",
		"ssh", "ssh.pub", "ssh_known_hosts", "dashboard-writer", "dashboard-writer.pub",
	} {
		files[name] = []byte(name + sentinel + "\x00\xff")
	}
	files["talos-secrets.yaml"] = []byte(partExport)
	wire, err := json.Marshal(map[string][]byte{partGuest: bytes.Repeat([]byte{9}, 32), "operator": bytes.Repeat([]byte{4}, 32)})
	must(t, err)
	files["wireguard.json"] = wire
	r, id := keyPair(t)
	first, err := (*Vault)(nil).SealKeys("test-lab", files, r)
	must(t, err)
	second, err := (*Vault)(nil).SealKeys("test-lab", files, r)
	must(t, err)
	if len(first) != 20 || first["trust"] != nil || first[recoveryKey] == nil {
		t.Fatal("expected one Key per identity plus the recovery Key")
	}
	for role, body := range first {
		if bytes.Equal(body, second[role]) || bytes.Contains(body, []byte(sentinel)) || !bytes.HasPrefix(body, []byte("age-encryption.org/v1\n")) {
			t.Fatal("expected randomized binary age ciphertext")
		}
	}
	got, _, err := OpenKeys("test-lab", first, id)
	must(t, err)
	if !maps.EqualFunc(got, files, bytes.Equal) {
		t.Fatal("credential data changed")
	}
}

func TestOpenNeverReturnsPartialData(t *testing.T) {
	r, id := keyPair(t)
	other, wrong := keyPair(t)
	files := testFiles()
	files["talosconfig"] = bytes.Repeat([]byte(sentinel), 4200)
	b, err := (*Vault)(nil).SealKeys("test-lab", files, r)
	must(t, err)
	for _, bad := range []age.Identity{wrong, nil, (*age.HybridIdentity)(nil), new(age.HybridIdentity)} {
		mustRefuse(t, "test-lab", b, bad)
	}
	mustRefuse(t, "another-instance", b, id)
	mustRefuse(t, "test-lab", nil, id)
	for role, body := range b {
		changed := maps.Clone(b)
		for _, data := range [][]byte{nil, body[:len(body)-1], append(bytes.Clone(body), 'x'), make([]byte, MaxCiphertext+1)} {
			changed[role] = data
			mustRefuse(t, "test-lab", changed, id)
		}
		for _, offset := range []int{0, len(body) / 2, len(body) - 1} {
			changed[role] = bytes.Clone(body)
			changed[role][offset] ^= 0x10
			mustRefuse(t, "test-lab", changed, id)
		}
	}
	plain, err := decrypt(b[recoveryKey], id)
	must(t, err)
	defer clear(plain)
	b[recoveryKey] = encryptRaw(t, plain, r, other)
	mustRefuse(t, "test-lab", b, id)
}

func TestRejectInvalidInputsAndEnvelopes(t *testing.T) {
	r, id := keyPair(t)
	good := testFiles()
	sealed, err := (*Vault)(nil).SealKeys("lab", good, r)
	must(t, err)
	for _, name := range []string{"", ".", "../test", "Test", "-test", "test-", strings.Repeat("x", 64)} {
		if b, err := (*Vault)(nil).SealKeys(name, good, r); err == nil || b != nil {
			t.Fatal("invalid instance accepted")
		}
		mustRefuse(t, name, sealed, id)
	}
	for _, bad := range []age.Recipient{nil, (*age.HybridRecipient)(nil), new(age.HybridRecipient), new(age.X25519Recipient)} {
		if b, err := (*Vault)(nil).SealKeys("lab", good, bad); err == nil || b != nil {
			t.Fatal("invalid recipient accepted")
		}
	}
	badFiles := []map[string][]byte{
		nil, {}, {"authority.json": {1}}, {"ssh": {1}}, {"known_hosts": {1}, "ssh": {1}},
		{"authority.json": {1}, "ssh": nil}, {"authority.json": {1}, "flux": {}},
		{"authority.json": {1}, "flux": make([]byte, MaxFile+1)},
		{"authority.json": {1}, "flux": make([]byte, MaxFile), "ssh": make([]byte, MaxFile)},
	}
	for _, name := range []string{
		"", "../talosconfig", "sub/ssh", "./ssh", "/etc/passwd", "ssh\x00", "ssh\\key", ".git/config",
		"policy.yaml", "grants.json", "install.yaml", "wipe", "controlplane.yaml", "worker.yaml", "recovery.key",
	} {
		files := testFiles()
		files[name] = []byte(sentinel)
		badFiles = append(badFiles, files)
	}
	for _, files := range badFiles {
		if b, err := (*Vault)(nil).SealKeys("lab", files, r); b != nil || !errors.Is(err, errFiles) {
			t.Fatal("invalid credentials accepted for sealing")
		}
	}
	tooMany := maps.Clone(sealed)
	for i := 0; i < maxKeys; i++ {
		tooMany[fmt.Sprintf("extra-%d", i)] = sealed["sops"]
	}
	mustRefuse(t, "lab", tooMany, id)
	sealed["sops"] = make([]byte, MaxCiphertext)
	sealed["machine"] = sealed["sops"]
	mustRefuse(t, "lab", sealed, id)
}

func TestRejectAmbiguousAuthenticatedJSON(t *testing.T) {
	r, id := keyPair(t)
	b, err := (*Vault)(nil).SealKeys("lab", testFiles(), r)
	must(t, err)
	plain, err := decrypt(b[recoveryKey], id)
	must(t, err)
	defer clear(plain)
	replace := func(from, to string) []byte {
		raw := bytes.Replace(plain, []byte(from), []byte(to), 1)
		if bytes.Equal(raw, plain) {
			t.Fatal("invalid test mutation")
		}
		return raw
	}
	for _, raw := range [][]byte{
		[]byte("not-json"),
		replace(indexVersion, "future"),
		replace(`"sops":`, `"sops":{},"sops":`),
		replace(`"Instance":`, `"Instance":"other","Instance":`),
		replace(`"Instance":`, `"instance":`),
		replace(`"Keys":`, `"grant":true,"Keys":`),
		replace(`"authority.json":`, `"authority.json":"YQ==","authority.json":`),
		replace(`"authority.json":`, `"../ssh":`),
		replace(`"Digest":"`, `"Digest":"*`),
		append(bytes.Clone(plain), '{', '}'),
		make([]byte, maxPlaintext+1),
	} {
		b[recoveryKey] = encryptRaw(t, raw, r)
		mustRefuse(t, "lab", b, id)
	}
}

func TestMaximumPayload(t *testing.T) {
	r, id := keyPair(t)
	for _, files := range []map[string][]byte{
		{"authority.json": {1}, "talosconfig": make([]byte, MaxFile), "kubeconfig": make([]byte, MaxFile-1)},
		{"authority.json": make([]byte, MaxFile), "known_hosts": make([]byte, MaxFile-1), "sops.agekey": {1}},
	} {
		b, err := (*Vault)(nil).SealKeys("x", files, r)
		must(t, err)
		got, _, err := OpenKeys("x", b, id)
		must(t, err)
		if !maps.EqualFunc(got, files, bytes.Equal) {
			t.Fatal("lost data at the payload limit")
		}
	}
}

func FuzzOpenKeys(f *testing.F) {
	r, id := keyPair(f)
	b, err := (*Vault)(nil).SealKeys("test-lab", testFiles(), r)
	must(f, err)
	f.Add(b[recoveryKey])
	f.Add([]byte("age-encryption.org/v1\n"))
	f.Fuzz(func(t *testing.T, input []byte) {
		trial := maps.Clone(b)
		trial[recoveryKey] = input
		files, vault, err := OpenKeys("test-lab", trial, id)
		if (err != nil && (files != nil || vault != nil)) || (err == nil && (vault == nil || !validFiles(files))) {
			t.Fatal("unexpected recovered data")
		}
	})
}
