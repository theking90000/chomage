package profile

import (
	"bytes"
	"crypto/ed25519"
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

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/recovery"
)

const fixtureName = "synthetic-lab"

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func load(t testing.TB, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	must(t, err)
	return b
}

func store(t testing.TB, path string, b []byte) {
	t.Helper()
	must(t, os.WriteFile(path, b, 0600))
}

func absent(t testing.TB, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("unexpected file or directory %q", filepath.Base(path))
	}
}

type keyPair struct{ cert, key string }

type fixtureCA struct {
	keyPair
	private ed25519.PrivateKey
	issuer  *x509.Certificate
	pin     string
}

func encodedPEM(label string, data []byte) string {
	return base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: label, Bytes: data}))
}

func encodedKey(t *testing.T, key ed25519.PrivateKey) string {
	t.Helper()
	b, err := x509.MarshalPKCS8PrivateKey(key)
	must(t, err)
	return encodedPEM("PRIVATE KEY", b)
}

func newCA(t *testing.T, name string) fixtureCA {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	now := time.Now()
	root := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name},
		NotBefore: now.Add(-48 * time.Hour), NotAfter: now.Add(48 * time.Hour),
		BasicConstraintsValid: true, IsCA: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	b, err := x509.CreateCertificate(rand.Reader, root, root, pub, priv)
	must(t, err)
	cert, err := x509.ParseCertificate(b)
	must(t, err)
	return fixtureCA{
		keyPair: keyPair{encodedPEM("CERTIFICATE", b), encodedKey(t, priv)},
		private: priv, issuer: cert, pin: fmt.Sprintf("sha256:%x", sha256.Sum256(b)),
	}
}

func (ca fixtureCA) client(t *testing.T, validUntil time.Time) keyPair {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	client := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "synthetic-client"},
		NotBefore: time.Now().Add(-4 * time.Hour), NotAfter: validUntil,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	b, err := x509.CreateCertificate(rand.Reader, client, ca.issuer, pub, ca.private)
	must(t, err)
	return keyPair{encodedPEM("CERTIFICATE", b), encodedKey(t, priv)}
}

type fixture struct {
	root, path, profile, offline string
	talosPath, kubePath          string
	tc, kc                       fixtureCA
	talos, kube                  keyPair
	draft, bound, secrets        []byte
}

func (f fixture) talosConfig(pair keyPair) []byte {
	return fmt.Appendf(nil, `context: synthetic-lab
contexts:
  synthetic-lab:
    endpoints: [192.0.2.10]
    nodes: [192.0.2.10]
    ca: %s
    crt: %s
    key: %s
`, f.tc.cert, pair.cert, pair.key)
}

func (f fixture) kubeConfig(pair keyPair) []byte {
	return fmt.Appendf(nil, `apiVersion: v1
kind: Config
current-context: test
contexts:
  - name: test
    context: {cluster: synthetic-lab, user: synthetic}
clusters:
  - name: synthetic-lab
    cluster:
      server: https://192.0.2.10:6443
      certificate-authority-data: %s
users:
  - name: synthetic
    user:
      client-certificate-data: %s
      client-key-data: %s
`, f.kc.cert, pair.cert, pair.key)
}

// Independently construct the wire format instead of round-tripping the
// production decoder's structs. Each signing authority has its own key.
func (f fixture) talosSecrets(t *testing.T) []byte {
	t.Helper()
	etcd, aggregator := newCA(t, "etcd"), newCA(t, "kubernetes-aggregator")
	_, serviceAccount, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	return fmt.Appendf(nil, `cluster:
  id: %s
  secret: %s
secrets:
  bootstraptoken: %s
  secretboxencryptionsecret: %s
trustdinfo:
  token: %s
certs:
  etcd:
    crt: %s
    key: %s
  k8s:
    crt: %s
    key: %s
  k8saggregator:
    crt: %s
    key: %s
  k8sserviceaccount:
    key: %s
  os:
    crt: %s
    key: %s
`, rand.Text(), rand.Text(), rand.Text(), rand.Text(), rand.Text(),
		etcd.cert, etcd.key, f.kc.cert, f.kc.key, aggregator.cert, aggregator.key,
		encodedKey(t, serviceAccount), f.tc.cert, f.tc.key)
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	base := t.TempDir()
	t.Setenv("HOME", base)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "private"))
	for _, env := range []string{"CHOMAGE_RECOVERY_IDENTITY", "CHOMAGE_PASSPHRASE_FD", "TALOSCONFIG", "KUBECONFIG", "SSH_AUTH_SOCK"} {
		t.Setenv(env, "")
	}
	f := &fixture{
		root: filepath.Join(base, "instance"), offline: filepath.Join(base, "offline.agekey"),
		tc: newCA(t, "talos"), kc: newCA(t, "kubernetes"),
		talosPath: filepath.Join(base, "input-talos"), kubePath: filepath.Join(base, "input-kube"),
	}
	f.path = filepath.Join(f.root, intent.RootFile)
	f.profile = filepath.Join(base, "private", "chomage", fixtureName)
	until := time.Now().Add(4 * time.Hour)
	f.talos, f.kube = f.tc.client(t, until), f.kc.client(t, until)
	f.secrets = f.talosSecrets(t)
	f.draft = []byte(`apiVersion: chomage.dev/v1
kind: Cluster
metadata: {name: synthetic-lab}
spec:
  talos: v1.14.8
  kubernetes: v1.37.1
  flux: v2.10.2
  # trust
  repository: ssh://git@github.com/synthetic/example.git
  syncNamespace: synthetic-sync
  workloadNamespace: synthetic-apps
---
apiVersion: chomage.dev/v1
kind: Machine
metadata: {name: cp}
spec:
  role: controlplane
  address: 192.0.2.10
  arch: amd64
  firmware: uefi
  identity:
    uuid: 2b6847c2-1108-4efb-82b8-c35fc0d368ad
    mac: "02:00:00:00:00:10"
    disk: /dev/vda
    bytes: 42949672960
`)
	f.bound = bytes.Replace(f.draft, []byte("# trust"), fmt.Appendf(nil,
		"trust:\n    talosCA: %s\n    kubernetesCA: %s\n    systemUID: 9ccf66eb-8197-495a-8a46-41edefb7b17e", f.tc.pin, f.kc.pin), 1)
	must(t, os.MkdirAll(f.root, 0700))
	store(t, f.path, f.draft)
	store(t, f.talosPath, f.talosConfig(f.talos))
	store(t, f.kubePath, f.kubeConfig(f.kube))
	t.Setenv("TALOSCONFIG", f.talosPath)
	t.Setenv("KUBECONFIG", f.kubePath)
	f.setupLegacyProfile(t)
	key, err := keyPath(fixtureName)
	must(t, err)
	store(t, f.offline, load(t, key))
	return f
}

// Older seal, activate and reissue workflows explicitly adopt a local
// operator profile. Production initialization keeps this session in memory.
func (f fixture) setupLegacyProfile(t *testing.T) {
	t.Helper()
	c, err := config(f.root)
	must(t, err)
	session, _, err := New(t.Context(), f.root, c, "key", InitialKeys{})
	must(t, err)
	defer session.Close()
	absent(t, f.profile)
	must(t, persist(f.root, c, session.box, session.files))
	must(t, recovery.Install(f.profile, privateProfile(session.files)))
}

func (f fixture) keyringPath(t *testing.T) string {
	t.Helper()
	files, err := intent.ReadFiles(f.root)
	must(t, err)
	path, err := files.Lookup("Keyring", fixtureName)
	must(t, err)
	if path == "" {
		t.Fatal("missing Keyring")
	}
	return filepath.Join(f.root, path)
}

func (f fixture) cipher(t *testing.T) []byte {
	t.Helper()
	data, err := readCipher(f.root, fixtureName)
	must(t, err)
	return data
}

// Alter an authenticated snapshot without going through production seal
// validation. The surrounding resource stream remains valid and discoverable.
func (f fixture) editRing(t *testing.T, edit func(*intent.Keyring)) {
	t.Helper()
	files, err := intent.ReadFiles(f.root)
	must(t, err)
	ring, err := files.Keyring(fixtureName)
	must(t, err)
	if ring == nil {
		t.Fatal("missing Keyring")
	}
	edit(ring)
	must(t, files.Put("Keyring", fixtureName, intent.KeysFile, *ring))
	path, err := files.Lookup("Keyring", fixtureName)
	must(t, err)
	store(t, filepath.Join(f.root, path), files[path])
}

func (f fixture) writeCipher(t *testing.T, data []byte) {
	t.Helper()
	f.editRing(t, func(ring *intent.Keyring) {
		encoded, err := armored(data)
		must(t, err)
		ring.Encrypted = encoded
	})
}

func (f fixture) seal(t *testing.T) {
	t.Helper()
	store(t, f.path, f.bound)
	must(t, Seal(t.Context(), f.root, Options{IncludePlatform: true, Signers: bytes.NewReader(f.secrets)}))
}

func (f fixture) cleanHome(t *testing.T) string {
	t.Helper()
	x := t.TempDir()
	t.Setenv("HOME", x)
	t.Setenv("XDG_CONFIG_HOME", x)
	t.Setenv("CHOMAGE_RECOVERY_IDENTITY", f.offline)
	t.Setenv("TALOSCONFIG", "")
	t.Setenv("KUBECONFIG", "")
	return filepath.Join(x, "chomage", fixtureName)
}
