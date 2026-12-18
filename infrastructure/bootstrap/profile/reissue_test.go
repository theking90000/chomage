package profile

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/recovery"
)

// Match the distinct Talos and Kubernetes certificate shapes. The expired
// windows deliberately do not overlap, so a shared verification clock fails.
func roleTemplate(talos, expired bool) *x509.Certificate {
	now := time.Now().UTC().Truncate(time.Second)
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(17),
		NotBefore:    now.Add(-time.Hour), NotAfter: now.Add(6 * time.Hour),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	if talos {
		leaf.Subject.Organization = []string{"os:reader"}
		if expired {
			leaf.NotBefore = now.Add(-40 * time.Hour)
			leaf.NotAfter = now.Add(-32 * time.Hour)
		}
	} else {
		leaf.Subject = pkix.Name{CommonName: "synthetic-client", Organization: []string{"test-group", "another-group"}}
		leaf.KeyUsage |= x509.KeyUsageKeyEncipherment
		if expired {
			leaf.NotBefore = now.Add(-31 * time.Hour)
			leaf.NotAfter = now.Add(-time.Hour)
		}
	}
	return leaf
}

func (ca fixtureCA) signedClient(t *testing.T, leaf *x509.Certificate) keyPair {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	b, err := x509.CreateCertificate(rand.Reader, leaf, ca.issuer, pub, ca.private)
	must(t, err)
	return keyPair{encodedPEM("CERTIFICATE", b), encodedKey(t, priv)}
}

func decodeLeaf(t *testing.T, b64 string) *x509.Certificate {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(b64)
	must(t, err)
	block, tail := pem.Decode(b)
	if block == nil || len(tail) != 0 {
		t.Fatal("invalid encoded client certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	must(t, err)
	return cert
}

func outputLeaf(t *testing.T, b []byte, talos bool) *x509.Certificate {
	t.Helper()
	if talos {
		var doc struct {
			Contexts map[string]struct{ Crt string }
		}
		must(t, yaml.Unmarshal(b, &doc))
		return decodeLeaf(t, doc.Contexts[fixtureName].Crt)
	}
	var doc struct {
		Users []struct{ User map[string]string }
	}
	must(t, yaml.Unmarshal(b, &doc))
	if len(doc.Users) != 1 {
		t.Fatal("unexpected Kubernetes user count")
	}
	return decodeLeaf(t, doc.Users[0].User["client-certificate-data"])
}

// Build an authentic snapshot as it might look years later without changing
// the system clock or weakening the normal Seal validator.
func (f fixture) replaceArchive(t *testing.T, change func(map[string][]byte)) {
	t.Helper()
	id, err := recovery.Identity(load(t, f.offline))
	must(t, err)
	r, err := recovery.Recipient(id)
	must(t, err)
	files, _, err := recovery.OpenKeys(fixtureName, f.cipher(t), id)
	must(t, err)
	change(files)
	cipher, err := (*recovery.Vault)(nil).SealKeys(fixtureName, files, r)
	must(t, err)
	f.writeCipher(t, cipher)
}

func TestReissueRespectsClientLifetimesAndRoles(t *testing.T) {
	for _, tc := range []struct {
		name        string
		talos, kube bool
	}{
		{"both", true, true}, {"talos-only", true, false}, {"kube-only", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.seal(t)
			for _, role := range []string{"git-writer", "dashboard-writer"} {
				must(t, Seal(t.Context(), f.root, Options{GenerateWriter: role}))
			}
			c, err := config(f.root)
			must(t, err)
			tt, kt := roleTemplate(true, tc.talos), roleTemplate(false, tc.kube)
			tp, kp := f.tc.signedClient(t, tt), f.kc.signedClient(t, kt)
			tData, kData := f.talosConfig(tp), f.kubeConfig(kp)
			f.replaceArchive(t, func(files map[string][]byte) { files["talosconfig"] = tData; files["kubeconfig"] = kData })
			normal := f.cleanHome(t)
			before := capture(t, f.root, f.profile)
			ta, ka := tt.NotBefore.Add(time.Minute), kt.NotBefore.Add(time.Minute)
			must(t, observe.CheckProfilesAt(c, tData, kData, ta, ka))
			if observe.CheckProfilesAt(c, tData, kData, time.Time{}, time.Time{}) == nil || observe.CheckProfilesAt(c, tData, kData, ka, ta) == nil {
				t.Fatal("historical verifier accepted the wrong time windows")
			}
			if _, err = Check(f.root, true); err == nil || Activate(f.path, c, true) == nil {
				t.Fatal("ordinary recovery accepted expired clients")
			}
			dest := filepath.Join(t.TempDir(), "ephemeral")
			start := time.Now().UTC().Truncate(time.Second)
			result, err := Reissue(t.Context(), f.root, dest)
			must(t, err)
			if result.Talos != tc.talos || result.Kubernetes != tc.kube {
				t.Fatal("replaced the wrong clients")
			}
			entries, err := os.ReadDir(dest)
			must(t, err)
			source, err := os.ReadDir(f.profile)
			must(t, err)
			if len(entries) != len(source) {
				t.Fatal("unexpected output profile contents")
			}
			for _, entry := range source {
				name := entry.Name()
				if name == "talosconfig" || name == "kubeconfig" {
					continue
				}
				if !bytes.Equal(load(t, filepath.Join(dest, name)), load(t, filepath.Join(f.profile, name))) {
					t.Fatal("operational credential changed")
				}
			}
			absent(t, filepath.Join(dest, "talos-secrets.yaml"))
			absent(t, filepath.Join(dest, "authority.json"))
			tOut, kOut := load(t, filepath.Join(dest, "talosconfig")), load(t, filepath.Join(dest, "kubeconfig"))
			must(t, observe.CheckProfiles(c, tOut, kOut))
			tCert, kCert := outputLeaf(t, tOut, true), outputLeaf(t, kOut, false)
			if !result.Expires.Equal(earlier(tCert.NotAfter, kCert.NotAfter)) {
				t.Fatal("incorrect expiry reported")
			}
			for _, client := range []struct {
				expired          bool
				input, output    []byte
				old, new, issuer *x509.Certificate
			}{
				{tc.talos, tData, tOut, decodeLeaf(t, tp.cert), tCert, f.tc.issuer},
				{tc.kube, kData, kOut, decodeLeaf(t, kp.cert), kCert, f.kc.issuer},
			} {
				old, new := client.old, client.new
				if !client.expired {
					if !bytes.Equal(client.input, client.output) {
						t.Fatal("modified an unexpired credential")
					}
					continue
				}
				must(t, new.CheckSignatureFrom(client.issuer))
				if !bytes.Equal(old.RawSubject, new.RawSubject) || !bytes.Equal(old.RawIssuer, new.RawIssuer) ||
					bytes.Equal(old.RawSubjectPublicKeyInfo, new.RawSubjectPublicKeyInfo) || old.SerialNumber.Cmp(new.SerialNumber) == 0 {
					t.Fatal("changed the original roles or reused key material")
				}
				if new.IsCA || new.KeyUsage != x509.KeyUsageDigitalSignature || len(new.ExtKeyUsage) != 1 || new.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
					t.Fatal("issued excess certificate privileges")
				}
				if new.NotBefore.Before(start) || new.NotAfter.After(client.issuer.NotAfter) || new.NotAfter.Sub(new.NotBefore) != min(24*time.Hour, old.NotAfter.Sub(old.NotBefore)) {
					t.Fatal("incorrect replacement lifetime")
				}
			}
			absent(t, normal)
			if os.Getenv("TALOSCONFIG") != "" || os.Getenv("KUBECONFIG") != "" {
				t.Fatal("changed the active pair")
			}
			assertSame(t, before, f.root, f.profile)
		})
	}
}

func TestReissueRequiresFreshDestination(t *testing.T) {
	f := newFixture(t)
	f.seal(t)
	f.replaceArchive(t, func(files map[string][]byte) {
		files["talosconfig"] = f.talosConfig(f.tc.signedClient(t, roleTemplate(true, true)))
		files["kubeconfig"] = f.kubeConfig(f.kc.signedClient(t, roleTemplate(false, true)))
	})
	f.cleanHome(t)
	base := t.TempDir()
	copy := filepath.Join(base, "new")
	link := filepath.Join(base, "link")
	must(t, os.Symlink(f.root, link))
	before := capture(t, base, f.root, f.profile)
	for _, path := range []string{"", "relative", base, f.profile, filepath.Join(f.root, "new"), filepath.Join(link, "new")} {
		if _, err := Reissue(t.Context(), f.root, path); err == nil {
			t.Fatal("unsafe or existing destination accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Reissue(ctx, f.root, copy); err == nil {
		t.Fatal("cancelled reissue succeeded")
	}
	assertSame(t, before, base, f.root, f.profile)
}

func (f fixture) mustRejectReissue(t *testing.T) {
	t.Helper()
	before := capture(t, f.root, f.profile)
	destination := filepath.Join(t.TempDir(), "temporary")
	result, err := Reissue(t.Context(), f.root, destination)
	if err == nil || result != (Reissued{}) {
		t.Fatal("accepted unsafe credentials for reissue")
	}
	for _, key := range []string{f.tc.key, f.kc.key, f.kube.key, f.talos.key} {
		if bytes.Contains([]byte(err.Error()), []byte(key)) {
			t.Fatal("exposed credentials in an error")
		}
	}
	absent(t, destination)
	assertSame(t, before, f.root, f.profile)
}

func TestReissueFailsClosedBeforeUsingSigners(t *testing.T) {
	f := newFixture(t)
	f.seal(t)
	f.cleanHome(t)
	path := f.keyringPath(t)
	original := load(t, path)
	for _, variant := range []string{
		"current", "missing-signers", "missing-talos", "missing-kube", "wrong-signer", "bad-ca-key",
		"wrong-client-key", "metadata", "talos-endpoint", "kube-endpoint", "untrusted-issuer",
		"before-ca-existed", "future", "invalid-window", "no-talos-role", "invalid-talos-group", "no-kube-identity",
		"extra-subject", "server", "wildcard", "signer", "unexpected-extension", "aliased-credential",
	} {
		t.Run(variant, func(t *testing.T) {
			store(t, path, original)
			f.replaceArchive(t, func(files map[string][]byte) {
				tt, kt := roleTemplate(true, true), roleTemplate(false, true)
				switch variant {
				case "current":
					tt = roleTemplate(true, false)
					kt = roleTemplate(false, false)
				case "before-ca-existed":
					tt.NotBefore = f.tc.issuer.NotBefore.Add(-4 * time.Hour)
					tt.NotAfter = f.tc.issuer.NotBefore.Add(-time.Hour)
				case "future":
					kt.NotBefore = time.Now().Add(time.Hour)
					kt.NotAfter = time.Now().Add(2 * time.Hour)
				case "invalid-window":
					tt.NotBefore = tt.NotAfter
				case "no-talos-role":
					tt.Subject.Organization = nil
				case "invalid-talos-group":
					tt.Subject.Organization = []string{"system:masters"}
				case "no-kube-identity":
					kt.Subject.CommonName = ""
				case "extra-subject":
					kt.Subject.OrganizationalUnit = []string{"unexpected"}
				case "server":
					kt.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
				case "wildcard":
					kt.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageAny}
				case "signer":
					tt.IsCA = true
					tt.BasicConstraintsValid = true
					tt.KeyUsage |= x509.KeyUsageCertSign
				case "unexpected-extension":
					kt.DNSNames = []string{"synthetic.invalid"}
				}
				files["talosconfig"] = f.talosConfig(f.tc.signedClient(t, tt))
				files["kubeconfig"] = f.kubeConfig(f.kc.signedClient(t, kt))
				switch variant {
				case "missing-signers":
					delete(files, "talos-secrets.yaml")
				case "missing-talos":
					delete(files, "talosconfig")
				case "missing-kube":
					delete(files, "kubeconfig")
				case "wrong-signer":
					foreign := newCA(t, "foreign")
					contents := bytes.Replace(f.secrets, []byte(f.tc.cert), []byte(foreign.cert), 1)
					files["talos-secrets.yaml"] = bytes.Replace(contents, []byte(f.tc.key), []byte(foreign.key), 1)
				case "bad-ca-key":
					files["talos-secrets.yaml"] = bytes.Replace(f.secrets, []byte(f.tc.key), []byte(f.kc.key), 1)
				case "wrong-client-key":
					pair := f.tc.signedClient(t, tt)
					pair.key = f.kube.key
					files["talosconfig"] = f.talosConfig(pair)
				case "metadata":
					files["authority.json"] = []byte("{}")
				case "talos-endpoint":
					files["talosconfig"] = bytes.Replace(files["talosconfig"], []byte("192.0.2.10"), []byte("192.0.2.11"), 1)
				case "kube-endpoint":
					files["kubeconfig"] = bytes.Replace(files["kubeconfig"], []byte("192.0.2.10"), []byte("192.0.2.11"), 1)
				case "untrusted-issuer":
					files["kubeconfig"] = f.kubeConfig(f.tc.signedClient(t, kt))
				case "aliased-credential":
					files["talosconfig"] = bytes.Replace(files["talosconfig"], []byte("crt: "), []byte("crt: &other "), 1)
				}
			})
			f.mustRejectReissue(t)
		})
	}
}

func TestReissueHonorsCurrentCAExpiry(t *testing.T) {
	for _, remaining := range []time.Duration{-time.Hour, 15 * time.Minute} {
		t.Run(remaining.String(), func(t *testing.T) {
			f := newFixture(t)
			f.seal(t)
			f.cleanHome(t)
			// Supply an otherwise consistent, pinned issuer that was valid
			// during the archived client lifetime but expires at this boundary.
			ca := *f.tc.issuer
			ca.NotAfter = time.Now().UTC().Truncate(time.Second).Add(remaining)
			der, err := x509.CreateCertificate(rand.Reader, &ca, &ca, ca.PublicKey, f.tc.private)
			must(t, err)
			trust := fmt.Sprintf("sha256:%x", sha256.Sum256(der))
			store(t, f.path, bytes.Replace(f.bound, []byte(f.tc.pin), []byte(trust), 1))
			c, err := config(f.root)
			must(t, err)
			oldCert := f.tc.cert
			f.tc.cert = encodedPEM("CERTIFICATE", der)
			f.replaceArchive(t, func(files map[string][]byte) {
				files["authority.json"] = authority(c)
				files["talos-secrets.yaml"] = bytes.Replace(f.secrets, []byte(oldCert), []byte(f.tc.cert), 1)
				files["talosconfig"] = f.talosConfig(f.tc.signedClient(t, roleTemplate(true, true)))
				files["kubeconfig"] = f.kubeConfig(f.kc.signedClient(t, roleTemplate(false, true)))
			})
			if remaining < 0 {
				f.mustRejectReissue(t)
				return
			}
			dest := filepath.Join(t.TempDir(), "temporary")
			result, err := Reissue(t.Context(), f.root, dest)
			must(t, err)
			leaf := outputLeaf(t, load(t, filepath.Join(dest, "talosconfig")), true)
			if !leaf.NotAfter.Equal(ca.NotAfter) || !result.Expires.Equal(ca.NotAfter) {
				t.Fatal("new client outlives its signing authority")
			}
		})
	}
}

func TestTalosIssuerKeyLabels(t *testing.T) {
	f := newFixture(t)
	var export talosSecrets
	must(t, yaml.Unmarshal(f.secrets, &export))
	// Talos labels the PKCS#8 Ed25519 signer explicitly. Its EC signers use
	// traditional SEC1 encoding and a different PEM label.
	osKey, err := x509.MarshalPKCS8PrivateKey(f.tc.private)
	must(t, err)
	// Preserve the native export layout, including omission of the unused
	// encryption scheme, while substituting only the signers under test.
	f.secrets = bytes.Replace(f.secrets, []byte(export.Certs.OS.Key), []byte(encodedPEM("ED25519 PRIVATE KEY", osKey)), 1)
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, err)
	ecDER, err := x509.MarshalECPrivateKey(ecKey)
	must(t, err)
	template := x509.Certificate{
		Subject: pkix.Name{CommonName: "synthetic-etcd"}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: f.kc.issuer.NotBefore, NotAfter: f.kc.issuer.NotAfter, KeyUsage: x509.KeyUsageCertSign,
	}
	cert, err := x509.CreateCertificate(rand.Reader, &template, &template, &ecKey.PublicKey, ecKey)
	must(t, err)
	f.secrets = bytes.Replace(f.secrets, []byte(export.Certs.Etcd.Crt), []byte(encodedPEM("CERTIFICATE", cert)), 1)
	f.secrets = bytes.Replace(f.secrets, []byte(export.Certs.Etcd.Key), []byte(encodedPEM("EC PRIVATE KEY", ecDER)), 1)
	f.seal(t)
	if s, err := Check(f.root, false); err != nil || !s.Signers {
		t.Fatalf("expected verified signer backup, got %v", err)
	}
	f.replaceArchive(t, func(files map[string][]byte) {
		files["talosconfig"] = f.talosConfig(f.tc.signedClient(t, roleTemplate(true, true)))
		files["kubeconfig"] = f.kubeConfig(f.kc.signedClient(t, roleTemplate(false, true)))
	})
	f.cleanHome(t)
	dest := filepath.Join(t.TempDir(), "temporary")
	_, err = Reissue(t.Context(), f.root, dest)
	must(t, err)
	absent(t, filepath.Join(dest, "talos-secrets.yaml"))
}

func TestRecoveryNeverPublishesSignerAsOperationalKey(t *testing.T) {
	f := newFixture(t)
	f.seal(t)
	f.cleanHome(t)
	path := f.keyringPath(t)
	original := load(t, path)
	for _, variant := range []string{"ssh", "copied-export"} {
		t.Run(variant, func(t *testing.T) {
			store(t, path, original)
			f.replaceArchive(t, func(files map[string][]byte) {
				if variant == "ssh" {
					block, err := ssh.MarshalPrivateKey(f.tc.private, "synthetic")
					must(t, err)
					public, err := ssh.NewPublicKey(f.tc.issuer.PublicKey)
					must(t, err)
					files["ssh"] = pem.EncodeToMemory(block)
					files["ssh.pub"] = ssh.MarshalAuthorizedKey(public)
					// Keep public and encrypted keys consistent. The specific
					// issuer reuse check must still reject this profile.
					f.editRing(t, func(r intent.KeySet) {
						r["machine"] = intent.Key{PublicKey: string(bytes.TrimSpace(files["ssh.pub"])), Encrypted: r["machine"].Encrypted}
					})
				} else {
					files["ssh_known_hosts"] = bytes.Clone(f.secrets)
				}
			})
			if _, err := Check(f.root, true); err == nil {
				t.Fatal("restored a signer as an operational key")
			}
			f.replaceArchive(t, func(files map[string][]byte) {
				files["talosconfig"] = f.talosConfig(f.tc.signedClient(t, roleTemplate(true, true)))
				files["kubeconfig"] = f.kubeConfig(f.kc.signedClient(t, roleTemplate(false, true)))
			})
			f.mustRejectReissue(t)
		})
	}
}

func TestReissueWithOnlyOnePassphrase(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping full-cost passphrase derivations")
	}
	f := newFixture(t)
	f.seal(t)
	id, err := recovery.Identity(load(t, f.offline))
	must(t, err)
	files, _, err := recovery.OpenKeys(fixtureName, f.cipher(t), id)
	must(t, err)
	files["talosconfig"] = f.talosConfig(f.tc.signedClient(t, roleTemplate(true, true)))
	files["kubeconfig"] = f.kubeConfig(f.kc.signedClient(t, roleTemplate(false, true)))
	secret := rand.Text()
	r, _, err := recovery.Passphrase([]byte(secret))
	must(t, err)
	cipher, err := (*recovery.Vault)(nil).SealKeys(fixtureName, files, r)
	must(t, err)
	f.writeCipher(t, cipher)
	before := capture(t, f.root)
	f.cleanHome(t)
	t.Setenv("CHOMAGE_RECOVERY_IDENTITY", "")
	supplyPassword(t, secret)
	destination := filepath.Join(t.TempDir(), "temporary")
	result, err := Reissue(t.Context(), f.root, destination)
	must(t, err)
	if !result.Talos || !result.Kubernetes {
		t.Fatal("did not recover both expired clients")
	}
	c, err := config(f.root)
	must(t, err)
	must(t, observe.CheckProfiles(c, load(t, filepath.Join(destination, "talosconfig")), load(t, filepath.Join(destination, "kubeconfig"))))
	absent(t, filepath.Join(destination, "talos-secrets.yaml"))
	assertSame(t, before, f.root)
}
