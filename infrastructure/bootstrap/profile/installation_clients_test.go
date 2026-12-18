package profile

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"maps"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

func desiredCopy(t *testing.T, c intent.Config, ring intent.KeySet) string {
	t.Helper()
	files, err := intent.Split(c)
	must(t, err)
	must(t, files.PutKeys(ring))
	root := t.TempDir()
	for name, data := range files {
		store(t, filepath.Join(root, name), data)
	}
	return root
}

// Replace a native leaf with another validly signed leaf without changing
// the authority, endpoints, profile labels, or other credentials.
func changeInstallationLeaf(t *testing.T, c intent.Config, files map[string][]byte, talos bool, edit func(*x509.Certificate)) {
	t.Helper()
	var export talosSecrets
	must(t, yaml.Unmarshal(files["talos-secrets.yaml"], &export))
	name := "kubeconfig"
	ca := export.Certs.K8s.signingPair(c.Cluster.Trust.KubernetesCA)
	if talos {
		name = "talosconfig"
		ca = export.Certs.OS.signingPair(c.Cluster.Trust.TalosCA)
	}
	client, err := originalClient(files[name], ca, c.Cluster.Name, talos, time.Now())
	must(t, err)
	template := roleTemplate(talos, true)
	template.Subject = client.leaf.Subject
	template.NotBefore, template.NotAfter = client.leaf.NotBefore, client.leaf.NotAfter
	edit(template)
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	defer clear(key)
	crt, err := x509.CreateCertificate(rand.Reader, template, ca.Leaf, pub, ca.PrivateKey)
	must(t, err)
	client.cert.SetString(encodedPEM("CERTIFICATE", crt))
	client.key.SetString(encodedKey(t, key))
	files[name], err = yaml.Marshal(&client.doc)
	must(t, err)
}

func TestInstallationHistoricalIdentity(t *testing.T) {
	f, c, ring, expiry := nativeDesired(t, "", true)
	path := f.keyringPath(t)
	base := load(t, path)
	reject := func(t *testing.T, root string, candidate intent.Config) {
		t.Helper()
		before := capture(t, root, f.profile)
		s, err := OpenDesired(t.Context(), root, candidate)
		if err == nil || s != nil {
			t.Fatal("invalid historical evidence accepted")
		}
		assertSame(t, before, root, f.profile)
	}
	bad := c
	bad.Machines = maps.Clone(c.Machines)
	m := bad.Machines["cp"]
	m.Address = "192.0.2.111"
	bad.Machines["cp"] = m
	reject(t, desiredCopy(t, bad, ring), bad)
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(expiry.Add(2 * time.Hour)))
		for _, variant := range []string{
			"Talos role", "Kubernetes group", "Kubernetes subject", "non-overlap", "renamed context",
			"namespace", "extra node", "worker endpoint", "physical Talos", "physical Kubernetes",
			"no signatures", "partial clients", "wrong signer", "missing tunnel",
		} {
			store(t, path, base)
			f.replaceArchive(t, func(files map[string][]byte) {
				replace := func(key, old, updated string) {
					t.Helper()
					got := bytes.ReplaceAll(files[key], []byte(old), []byte(updated))
					if bytes.Equal(files[key], got) {
						t.Fatal("fixture mismatch", variant)
					}
					files[key] = got
				}
				switch variant {
				case "Talos role":
					changeInstallationLeaf(t, c, files, true, func(cert *x509.Certificate) {
						cert.Subject.Organization = []string{"os:reader"}
					})
				case "Kubernetes group":
					changeInstallationLeaf(t, c, files, false, func(cert *x509.Certificate) {
						cert.Subject.Organization = []string{"system:masters", "extra"}
					})
				case "Kubernetes subject":
					changeInstallationLeaf(t, c, files, false, func(cert *x509.Certificate) {
						cert.Subject.CommonName = "other"
					})
				case "non-overlap":
					changeInstallationLeaf(t, c, files, false, func(cert *x509.Certificate) {
						cert.NotBefore, cert.NotAfter = expiry, expiry.Add(time.Hour)
					})
					// The separate historical clocks used for imported clients
					// would accept this impossible native installation pair.
					access, e := accessConfig(c, files)
					must(t, e)
					must(t, observe.CheckProfilesAt(access, files["talosconfig"], files["kubeconfig"],
						expiry.Add(-time.Hour), expiry.Add(time.Minute)))
				case "renamed context":
					replace("kubeconfig", "admin@"+fixtureName, "other@"+fixtureName)
				case "namespace":
					replace("kubeconfig", "namespace: default", "namespace: other")
				case "extra node":
					replace("talosconfig", "endpoints:", "nodes: [10.68.0.1]\n        endpoints:")
				case "worker endpoint":
					replace("kubeconfig", "10.68.0.1", "10.68.0.2")
				case "physical Talos":
					replace("talosconfig", "10.68.0.1", "192.0.2.10")
				case "physical Kubernetes":
					replace("kubeconfig", "10.68.0.1", "192.0.2.10")
				case "no signatures":
					delete(files, "talos-secrets.yaml")
				case "partial clients":
					delete(files, "talosconfig")
				case "wrong signer":
					files["talos-secrets.yaml"] = f.secrets
				case "missing tunnel":
					delete(files, tunnelFile)
				}
			})
			reject(t, f.root, c)
		}
		store(t, path, base)
		// If only Talos expired, the original valid Kubernetes client
		// must remain unchanged even during temporary use.
		f.replaceArchive(t, func(files map[string][]byte) {
			changeInstallationLeaf(t, c, files, false, func(cert *x509.Certificate) {
				cert.NotAfter = time.Now().Add(time.Hour)
			})
		})
		s, err := OpenDesired(t.Context(), f.root, c)
		must(t, err)
		defer s.Close()
		if len(s.pending) != 0 {
			t.Fatal("mere unlock issued credentials")
		}
		_, err = s.Runtime()
		must(t, err)
		if len(s.pending) != 1 || s.pending["talosconfig"] == nil {
			t.Fatal("unchanged credentials were restaged")
		}
		must(t, s.Verify(f.root, c))
	})
}

func nativeDesired(t *testing.T, password string, tunnel bool) (*fixture, intent.Config, intent.KeySet, time.Time) {
	t.Helper()
	if _, err := exec.LookPath("talosctl"); err != nil {
		t.Skip("requires local talosctl")
	}
	f := newFixture(t)
	c, err := config(f.root)
	must(t, err)
	m := c.Machines["cp"]
	host, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	pub, err := ssh.NewPublicKey(host)
	must(t, err)
	m.Hostname, m.Firmware = "cp", "bios"
	m.Provisioning = &intent.Provisioning{User: "debian", Port: 22, HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))), Link: "ens3", AdminIPv4: "198.51.100.40/32"}
	c.Machines["cp"] = m
	if tunnel {
		c.Tunnel = &intent.Tunnel{Name: "backbone", Hub: "cp", Endpoint: "203.0.113.17:51820", Subnet: "10.68.0.0/24"}
	}
	mode := "key"
	if password != "" {
		mode = "passphrase"
		supplyPassword(t, password)
	}
	s, first, err := New(t.Context(), t.TempDir(), c, mode, InitialKeys{Publisher: true})
	must(t, err)
	s.Close()
	draft := desiredCopy(t, c, first)
	f.cleanHome(t)
	if password != "" {
		t.Setenv("CHOMAGE_RECOVERY_IDENTITY", "")
		supplyPassword(t, password)
	}
	original := capture(t, draft, f.profile)
	s, err = OpenDesired(t.Context(), draft, c)
	must(t, err)
	defer s.Close()
	must(t, s.Verify(draft, c))
	if s.temp != "" || s.files["talosconfig"] != nil || len(s.pending) != 0 {
		t.Fatal("unlocking a fresh draft created credentials")
	}
	c, ring, err := s.Intent(t.Context(), c)
	must(t, err)
	assertSame(t, original, draft, f.profile)
	end := outputLeaf(t, s.files["talosconfig"], true).NotAfter
	if later := outputLeaf(t, s.files["kubeconfig"], false).NotAfter; later.After(end) {
		end = later
	}
	f.root = desiredCopy(t, c, ring)
	must(t, s.Verify(f.root, c))
	return f, c, ring, end
}

func checkClientEndpoint(t *testing.T, tc, kc []byte, want string) {
	t.Helper()
	var talos, kube yaml.Node
	must(t, yaml.Unmarshal(tc, &talos))
	must(t, yaml.Unmarshal(kc, &kube))
	context := field(field(talos.Content[0], "contexts"), fixtureName)
	cluster := field(onlyItem(kube.Content[0], "clusters"), "cluster")
	if !equalString(onlyItem(context, "endpoints"), want) || field(context, "nodes") != nil ||
		!equalString(field(cluster, "server"), "https://"+want+":6443") {
		t.Fatal("client endpoint changed during recovery")
	}
}
