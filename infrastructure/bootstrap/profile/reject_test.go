package profile

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/recovery"
)

func (f fixture) mustRejectSeal(t *testing.T, opts Options) {
	t.Helper()
	before := capture(t, f.root, f.profile)
	err := Seal(t.Context(), f.root, opts)
	if err == nil {
		t.Fatal("unexpectedly accepted invalid recovery material")
	}
	for _, sensitive := range []string{f.tc.key, f.kc.key, f.kube.key, f.talos.key, "synthetic-private-marker"} {
		if strings.Contains(err.Error(), sensitive) {
			t.Fatal("credential leaked in error")
		}
	}
	assertSame(t, before, f.root, f.profile)
}

func extraPEM(t *testing.T, original, extra string) string {
	t.Helper()
	a, err := base64.StdEncoding.DecodeString(original)
	must(t, err)
	b, err := base64.StdEncoding.DecodeString(extra)
	must(t, err)
	return base64.StdEncoding.EncodeToString(append(a, b...))
}

func TestSealProtectsSigningAuthority(t *testing.T) {
	f := newFixture(t)
	store(t, f.path, f.bound)
	for name, pair := range map[string]keyPair{
		"issuer-as-client":  f.tc.keyPair,
		"extra-private-key": {cert: f.talos.cert, key: extraPEM(t, f.talos.key, f.tc.key)},
		"extra-key-in-cert": {cert: extraPEM(t, f.talos.cert, f.tc.key), key: f.talos.key},
	} {
		t.Run(name, func(t *testing.T) {
			store(t, f.talosPath, f.talosConfig(pair))
			f.mustRejectSeal(t, Options{IncludePlatform: true, Signers: bytes.NewReader(f.secrets)})
		})
	}
}

func TestSealSeparatesGitRoles(t *testing.T) {
	f := newFixture(t)
	for _, suffix := range []string{"", ".pub"} {
		store(t, filepath.Join(f.profile, "dashboard-writer"+suffix), load(t, filepath.Join(f.profile, "flux"+suffix)))
	}
	f.mustRejectSeal(t, Options{})
}

func TestSealRejectsInvalidPlatformPair(t *testing.T) {
	f := newFixture(t)
	store(t, f.path, f.bound)
	talos, kube := f.talosConfig(f.talos), f.kubeConfig(f.kube)
	expired := time.Now().Add(-time.Hour)
	for name, input := range map[string]struct{ talos, kube []byte }{
		"expired-talos":             {f.talosConfig(f.tc.client(t, expired)), kube},
		"expired-kube":              {talos, f.kubeConfig(f.kc.client(t, expired))},
		"wrong-signer":              {f.talosConfig(f.kube), kube},
		"wrong-private-key":         {talos, f.kubeConfig(keyPair{f.kube.cert, f.talos.key})},
		"unexpected-talos-endpoint": {bytes.Replace(talos, []byte("192.0.2.10"), []byte("192.0.2.11"), 1), kube},
		"unexpected-kube-endpoint":  {talos, bytes.Replace(kube, []byte("192.0.2.10"), []byte("192.0.2.11"), 1)},
		"extra-kube-context":        {talos, append(bytes.Clone(kube), []byte("---\ncurrent-context: synthetic-private-marker\n")...)},
		"unexpected-exec":           {talos, append(bytes.Clone(kube), []byte("      exec: {command: synthetic-private-marker}\n")...)},
	} {
		t.Run(name, func(t *testing.T) {
			store(t, f.talosPath, input.talos)
			store(t, f.kubePath, input.kube)
			f.mustRejectSeal(t, Options{IncludePlatform: true})
		})
	}
}

func TestSealRejectsInvalidSignerExports(t *testing.T) {
	f := newFixture(t)
	store(t, f.path, f.bound)
	foreign := newCA(t, "other-os")
	wrongCA := bytes.Replace(f.secrets, []byte(f.tc.cert), []byte(foreign.cert), 1)
	wrongCA = bytes.Replace(wrongCA, []byte(f.tc.key), []byte(foreign.key), 1)
	for name, data := range map[string][]byte{
		"empty": nil, "oversized": make([]byte, recovery.MaxFile+1),
		"valid-foreign-issuer":    wrongCA,
		"wrong-private-key":       bytes.Replace(f.secrets, []byte(f.tc.key), []byte(f.kc.key), 1),
		"missing-service-account": bytes.Replace(f.secrets, []byte("k8sserviceaccount:"), []byte("unknown:"), 1),
		"missing-cluster":         bytes.Replace(f.secrets, []byte("cluster:"), []byte("missing:"), 1),
		"ambiguous-encryption":    bytes.Replace(f.secrets, []byte("secrets:"), []byte("secrets:\n  aescbcencryptionsecret: synthetic-private-marker"), 1),
		"machine-install":         append(bytes.Clone(f.secrets), []byte("machine:\n  install:\n    wipe: true\n")...),
		"multiple-documents":      append(bytes.Clone(f.secrets), []byte("---\ncluster: {id: synthetic-private-marker}\n")...),
	} {
		t.Run(name, func(t *testing.T) {
			f.mustRejectSeal(t, Options{IncludePlatform: true, Signers: bytes.NewReader(data)})
		})
	}
}

// A copy in another path still gives a cluster-held reader the same private
// key as the recovery operator. Compare key identities across both domains.
func TestRecoveryKeyDistinctFromOperationalRoles(t *testing.T) {
	f := newFixture(t)
	for _, role := range []string{"flux", "sops.agekey"} {
		t.Run(role, func(t *testing.T) {
			other := *f
			other.root = t.TempDir()
			store(t, filepath.Join(other.root, "other.yaml"), f.draft)
			key := filepath.Join(t.TempDir(), "independent")
			store(t, key, load(t, filepath.Join(f.profile, role)))
			t.Setenv("CHOMAGE_RECOVERY_IDENTITY", key)
			other.mustRejectSeal(t, Options{Mode: "key"})
		})
	}
}

func TestSealRequiresExplicitPrivatePair(t *testing.T) {
	f := newFixture(t)
	store(t, f.path, f.bound)
	f.mustRejectSeal(t, Options{}) // Existing environment files require explicit opt-in.
	for _, variant := range []string{"missing", "relative", "symlink", "hardlink", "checkout", "shared"} {
		t.Run(variant, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "kubeconfig")
			switch variant {
			case "missing":
				p = ""
			case "relative":
				p = "kubeconfig"
			case "symlink":
				must(t, os.Symlink(f.kubePath, p))
			case "hardlink":
				must(t, os.Link(f.kubePath, p))
			case "checkout":
				p = filepath.Join(f.root, "kubeconfig")
				store(t, p, load(t, f.kubePath))
			case "shared":
				store(t, p, load(t, f.kubePath))
				must(t, os.Chmod(p, 0644))
			}
			t.Setenv("KUBECONFIG", p)
			f.mustRejectSeal(t, Options{IncludePlatform: true})
		})
	}
}

func (f fixture) mustRejectRestore(t *testing.T, dir string) {
	t.Helper()
	before := capture(t, f.root, f.profile)
	for _, install := range []bool{false, true} {
		s, err := Check(f.root, install)
		if err == nil || s != (Summary{}) {
			t.Fatal("untrusted recovery material accepted")
		}
		absent(t, dir)
	}
	assertSame(t, before, f.root, f.profile)
}

func TestRestoreRefusesChangedCheckoutOrKey(t *testing.T) {
	f := newFixture(t)
	f.seal(t)
	other, _, err := recovery.GenerateKey()
	must(t, err)
	bpath := f.keyringPath(t)
	cipher := f.cipher(t)["recovery"]
	cipher[len(cipher)-1] ^= 1
	wrongSOPS, err := age.GenerateX25519Identity()
	must(t, err)
	for label, change := range map[string]func(intent.KeySet){
		"ciphertext": func(r intent.KeySet) {
			encoded, err := armored(cipher)
			must(t, err)
			r["recovery"] = intent.Key{Encrypted: encoded}
		},
		"sops": func(r intent.KeySet) {
			r["sops"] = intent.Key{PublicKey: wrongSOPS.Recipient().String(), Encrypted: r["sops"].Encrypted}
		},
		"public-role-swap": func(r intent.KeySet) {
			a, b := r["machine"], r["flux"]
			a.PublicKey, b.PublicKey = b.PublicKey, a.PublicKey
			r["machine"], r["flux"] = a, b
		},
		"missing-role": func(r intent.KeySet) { delete(r, "flux") },
	} {
		t.Run(label, func(t *testing.T) {
			original := load(t, bpath)
			t.Cleanup(func() { store(t, bpath, original) })
			f.editRing(t, change)
			// The syntactically valid public document must fail only when
			// compared with the encrypted credentials.
			_, e := config(f.root)
			must(t, e)
			f.mustRejectRestore(t, f.cleanHome(t))
		})
	}
	for label, file := range map[string]struct {
		path string
		data []byte
	}{
		"wrong-key":      {f.offline, other},
		"repo":           {f.path, bytes.Replace(f.bound, []byte("example.git"), []byte("changed.git"), 1)},
		"system-uid":     {f.path, bytes.Replace(f.bound, []byte("9ccf66eb"), []byte("9ccf66ec"), 1)},
		"replaced-trust": {f.path, bytes.Replace(f.bound, []byte(f.tc.pin), []byte(newCA(t, "foreign").pin), 1)},
	} {
		t.Run(label, func(t *testing.T) {
			old := load(t, file.path)
			t.Cleanup(func() { store(t, file.path, old) })
			store(t, file.path, file.data)
			f.mustRejectRestore(t, f.cleanHome(t))
		})
	}
	for _, kind := range []string{"missing", "checkout", "symlink", "shared"} {
		t.Run("identity-"+kind, func(t *testing.T) {
			dir := f.cleanHome(t)
			p := filepath.Join(t.TempDir(), "identity")
			switch kind {
			case "checkout":
				p = filepath.Join(f.root, "private.agekey")
				store(t, p, load(t, f.offline))
			case "symlink":
				must(t, os.Symlink(f.offline, p))
			case "shared":
				store(t, p, load(t, f.offline))
				must(t, os.Chmod(p, 0644))
			}
			t.Setenv("CHOMAGE_RECOVERY_IDENTITY", p)
			f.mustRejectRestore(t, dir)
		})
	}
}

func TestCheckValidatesAuthenticatedContents(t *testing.T) {
	f := newFixture(t)
	f.seal(t)
	id, err := recovery.Identity(load(t, f.offline))
	must(t, err)
	r, err := recovery.Recipient(id)
	must(t, err)
	valid := f.cipher(t)
	for _, variant := range []string{"missing-authority", "missing-talos", "missing-kube", "expired-client", "incomplete-signers", "bad-reader", "host-key", "mismatched-sops"} {
		t.Run(variant, func(t *testing.T) {
			files, _, err := recovery.OpenKeys(fixtureName, valid, id)
			must(t, err)
			switch variant {
			case "missing-authority":
				delete(files, "authority.json")
			case "missing-talos":
				delete(files, "talosconfig")
			case "missing-kube":
				delete(files, "kubeconfig")
			case "expired-client":
				files["talosconfig"] = f.talosConfig(f.tc.client(t, time.Now().Add(-time.Hour)))
			case "incomplete-signers":
				files["talos-secrets.yaml"] = []byte("certs: {}\n")
			case "bad-reader":
				delete(files, "flux.pub")
			case "host-key":
				files["known_hosts"] = append([]byte("github.com "), files["flux.pub"]...)
			case "mismatched-sops":
				files["sops.agekey"] = []byte("synthetic-private-marker")
			}
			cipher, err := (*recovery.Vault)(nil).SealKeys(fixtureName, files, r)
			if err != nil && (variant == "incomplete-signers" || variant == "bad-reader" || variant == "missing-authority") {
				return
			}
			must(t, err)
			f.writeCipher(t, cipher)
			f.mustRejectRestore(t, f.cleanHome(t))
		})
	}
}

func TestActivatePreservesExplicitAndPartialProfiles(t *testing.T) {
	f := newFixture(t)
	f.seal(t)
	c, err := config(f.root)
	must(t, err)
	before := capture(t, f.root, f.profile)
	// An explicit complete pair wins even if a dedicated profile exists.
	must(t, Activate(f.path, c, true))
	_, err = observe.Credentials(c)
	must(t, err)
	if os.Getenv("TALOSCONFIG") != f.talosPath || os.Getenv("KUBECONFIG") != f.kubePath {
		t.Fatal("explicit pair replaced")
	}
	t.Setenv("KUBECONFIG", "")
	if err = Activate(f.path, c, true); err == nil || os.Getenv("KUBECONFIG") != "" {
		t.Fatal("partial explicit pair silently completed")
	}
	dir := f.cleanHome(t)
	must(t, os.MkdirAll(dir, 0700))
	store(t, filepath.Join(dir, "kubeconfig"), load(t, f.kubePath))
	partial := capture(t, dir)
	if err = Activate(f.path, c, true); err == nil {
		t.Fatal("partial profile silently completed")
	}
	if _, err = Check(f.root, true); err == nil {
		t.Fatal("restore merged a partial profile")
	}
	if os.Getenv("KUBECONFIG") != "" || os.Getenv("TALOSCONFIG") != "" {
		t.Fatal("failed activation changed the active pair")
	}
	assertSame(t, partial, dir)
	assertSame(t, before, f.root, f.profile)
}
