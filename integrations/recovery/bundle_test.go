package recovery

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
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

func mustRefuse(t *testing.T, name string, b []byte, id age.Identity) {
	t.Helper()
	files, err := Open(name, b, id)
	if files != nil || !errors.Is(err, errOpen) {
		t.Fatal("expected a generic error and no recovered files")
	}
}

func TestSealAllCredentials(t *testing.T) {
	files := make(map[string][]byte)
	for _, name := range []string{
		"authority.json", "talosconfig", "kubeconfig", "talos-secrets.yaml", "sops.agekey",
		"flux", "flux.pub", "known_hosts", "git-writer", "git-writer.pub",
		"ssh", "ssh.pub", "ssh_known_hosts", "dashboard-writer", "dashboard-writer.pub",
		"wireguard.json",
	} {
		files[name] = []byte(name + sentinel + "\x00\xff")
	}
	r, id := keyPair(t)
	first, err := Seal("test-lab", files, r)
	must(t, err)
	second, err := Seal("test-lab", files, r)
	must(t, err)
	if bytes.Equal(first, second) || bytes.Contains(first, []byte(sentinel)) || !bytes.HasPrefix(first, []byte("age-encryption.org/v1\n")) {
		t.Fatal("expected randomized binary age ciphertext")
	}
	got, err := Open("test-lab", first, id)
	must(t, err)
	if !reflect.DeepEqual(got, files) {
		t.Fatal("credential data changed")
	}
}

func TestOpenNeverReturnsPartialData(t *testing.T) {
	r, id := keyPair(t)
	other, wrong := keyPair(t)
	files := map[string][]byte{"talosconfig": bytes.Repeat([]byte(sentinel), 4200)}
	b, err := Seal("test-lab", files, r)
	must(t, err)
	mustRefuse(t, "test-lab", b, wrong)
	mustRefuse(t, "another-instance", b, id)
	mustRefuse(t, "test-lab", b, nil)
	mustRefuse(t, "test-lab", b, (*age.HybridIdentity)(nil))
	mustRefuse(t, "test-lab", b, new(age.HybridIdentity))
	mustRefuse(t, "test-lab", nil, id)
	mustRefuse(t, "test-lab", b[:len(b)-1], id)
	mustRefuse(t, "test-lab", append(bytes.Clone(b), 'x'), id)
	mustRefuse(t, "test-lab", make([]byte, MaxCiphertext+1), id)
	for _, offset := range []int{0, len(b) / 2, len(b) - 1} {
		modified := bytes.Clone(b)
		modified[offset] ^= 0x10
		mustRefuse(t, "test-lab", modified, id)
	}
	plain, err := json.Marshal(envelope{format, "test-lab", files})
	must(t, err)
	mustRefuse(t, "test-lab", encryptRaw(t, plain, r, other), id)
}

func TestRejectInvalidInputsAndEnvelopes(t *testing.T) {
	r, id := keyPair(t)
	good := map[string][]byte{"flux": []byte(sentinel)}
	for _, name := range []string{"", ".", "../test", "Test", "-test", "test-", strings.Repeat("x", 64)} {
		if b, err := Seal(name, good, r); err == nil || b != nil {
			t.Fatal("invalid instance accepted")
		}
	}
	for _, bad := range []age.Recipient{nil, (*age.HybridRecipient)(nil), new(age.HybridRecipient), new(age.X25519Recipient)} {
		if b, err := Seal("lab", good, bad); err == nil || b != nil {
			t.Fatal("invalid recipient accepted")
		}
	}
	badFiles := []map[string][]byte{
		nil, {}, {"ssh": nil}, {"flux": {}},
		{"flux": make([]byte, MaxFile+1)},
		{"flux": make([]byte, MaxFile), "ssh": make([]byte, MaxFile), "kubeconfig": {1}},
	}
	for _, name := range []string{
		"", "../talosconfig", "sub/ssh", "./ssh", "/etc/passwd", "ssh\x00", "ssh\\key", ".git/config",
		"policy.yaml", "grants.json", "install.yaml", "wipe", "controlplane.yaml", "worker.yaml", "recovery.key",
	} {
		badFiles = append(badFiles, map[string][]byte{name: []byte(sentinel)})
	}
	for _, files := range badFiles {
		if b, err := Seal("lab", files, r); b != nil || !errors.Is(err, errFiles) {
			t.Fatal("invalid credentials accepted for sealing")
		}
		plain, err := json.Marshal(envelope{format, "lab", files})
		must(t, err)
		mustRefuse(t, "lab", encryptRaw(t, plain, r), id)
	}
}

func TestRejectAmbiguousAuthenticatedJSON(t *testing.T) {
	r, id := keyPair(t)
	for _, raw := range []string{
		"not-json",
		`{"version":"future","instance":"lab","files":{"flux":"AQ=="}}`,
		`{"version":"chomage/recovery/v1","instance":"lab","files":{"flux":"AQ==","flux":"Ag=="}}`,
		`{"version":"chomage/recovery/v1","instance":"x","instance":"lab","files":{"flux":"AQ=="}}`,
		`{"version":"chomage/recovery/v1","Instance":"lab","files":{"flux":"AQ=="}}`,
		`{"version":"chomage/recovery/v1","instance":"lab","files":{"flux":"AQ=="},"grant":true}`,
		`{"version":"chomage/recovery/v1","instance":"lab","files":{"flux":"AQ=="}}{}`,
		`{"version":"chomage/recovery/v1","instance":"lab","files":{"flux":[1]}}`,
		`{"version":"chomage/recovery/v1","instance":"lab","files":{"flux":"invalid"}}`,
	} {
		mustRefuse(t, "lab", encryptRaw(t, []byte(raw), r), id)
	}
	mustRefuse(t, "lab", encryptRaw(t, make([]byte, maxPlaintext+1), r), id)
}

func TestMaximumPayload(t *testing.T) {
	files := map[string][]byte{"talosconfig": make([]byte, MaxFile), "kubeconfig": make([]byte, MaxFile)}
	r, id := keyPair(t)
	b, err := Seal("x", files, r)
	must(t, err)
	got, err := Open("x", b, id)
	must(t, err)
	if !reflect.DeepEqual(got, files) {
		t.Fatal("lost data at the payload limit")
	}
}

func FuzzOpen(f *testing.F) {
	r, id := keyPair(f)
	b, err := Seal("test-lab", map[string][]byte{"ssh": []byte(sentinel)}, r)
	must(f, err)
	f.Add(b)
	f.Add([]byte("age-encryption.org/v1\n"))
	f.Fuzz(func(t *testing.T, input []byte) {
		files, err := Open("test-lab", input, id)
		if (err != nil && files != nil) || (err == nil && !validFiles(files)) {
			t.Fatal("unexpected recovered data")
		}
	})
}
