package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/siderolabs/talos/pkg/machinery/client"
	talosconfig "github.com/siderolabs/talos/pkg/machinery/client/config"
	"github.com/siderolabs/talos/pkg/machinery/role"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	"k8s.io/client-go/tools/clientcmd"
)

func TestCertificateDuration(t *testing.T) {
	for s, want := range map[string]time.Duration{"7d": 168 * time.Hour, "1h30m": 90 * time.Minute, "30s": 30 * time.Second} {
		d, err := certificateDuration(s)
		if d != want || err != nil {
			t.Errorf("%s: %v %v", s, d, err)
		}
	}
	for _, s := range []string{"", "0", "0d", "-1h", "0.1s", "7", "123456789d", "forever"} {
		if _, err := certificateDuration(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestTalosconfigFlags(t *testing.T) {
	for _, args := range [][]string{{"--duration", "0d"}, {"--member", "node01"}, {"extra"}} {
		var out bytes.Buffer
		if err := exportConfig(append([]string{"talosconfig"}, args...), &out); err == nil || out.Len() != 0 {
			t.Fatalf("expected failure with empty stdout for %v", args)
		}
	}
}

func TestOfflineExport(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	repo(t)
	const pass = "test-password"
	session := invoke(t, "init", "2", "", "", pass, pass, "", "y", "", "192.0.2.10", "", "y", "y", "", "n", "y")
	t.Setenv("CHOMAGE_IDENTITY_personal", pass)
	// Exports should not depend on unstaged files or a live endpoint.
	check(t, os.WriteFile("cluster.yaml", []byte("invalid working copy"), 0600))
	var output bytes.Buffer
	export := func(args ...string) []byte {
		t.Helper()
		output.Reset()
		check(t, runCLI(append([]string{"export"}, args...), nil, &output))
		return bytes.Clone(output.Bytes())
	}
	workstation := string(export("wireguard"))
	node := string(export("wireguard", "--member", "node01"))
	public := func(cfg string) string {
		t.Helper()
		_, rest, ok := strings.Cut(cfg, "PrivateKey = ")
		if !ok || strings.Count(cfg, "PrivateKey = ") != 1 || strings.Count(cfg, "[Peer]") != 1 {
			t.Fatal("expected a single member and one peer")
		}
		key, _, _ := strings.Cut(rest, "\n")
		raw, err := wgtypes.ParseKey(key)
		check(t, err)
		defer clear(raw[:])
		if !strings.HasPrefix(cfg, "[Interface]\n") || raw[0]&7 != 0 || raw[31]&192 != 64 {
			t.Fatal("expected wg genkey format")
		}
		return raw.PublicKey().String()
	}
	if !strings.Contains(workstation, "Address = 10.68.0.1/32") || !strings.Contains(workstation, "PublicKey = "+public(node)+"\nAllowedIPs = 10.68.0.2/32\nEndpoint = 192.0.2.10:51820") ||
		!strings.Contains(node, "ListenPort = 51820") || !strings.Contains(node, "PublicKey = "+public(workstation)+"\nAllowedIPs = 10.68.0.1/32") || strings.Contains(node, "Endpoint = ") {
		t.Fatal("unexpected member or peer routing")
	}
	output.Reset()
	if err := runCLI([]string{"export", "wireguard", "--member", "missing"}, nil, &output); err == nil || output.Len() != 0 {
		t.Fatal("missing member must fail without writing a configuration")
	}
	for _, command := range []string{"kubeconfig", "talosconfig"} {
		var previous []byte
		for _, d := range []time.Duration{7 * 24 * time.Hour, 2 * time.Hour} {
			args := []string{command}
			if previous != nil {
				args = append(args, "--duration", "2h")
			}
			start := time.Now().Truncate(time.Second)
			caData, leaf, admin := readExport(t, command, export(args...))
			block, rest := pem.Decode(caData)
			if block == nil || block.Type != "CERTIFICATE" || len(rest) != 0 {
				t.Fatal("expected only the public CA certificate")
			}
			ca, err := x509.ParseCertificate(block.Bytes)
			check(t, err)

			check(t, leaf.CheckSignatureFrom(ca))
			if leaf.IsCA || !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageClientAuth) || !slices.Contains(leaf.Subject.Organization, admin) || bytes.Equal(previous, leaf.RawSubjectPublicKeyInfo) {
				t.Fatal("expected fresh admin client credentials")
			}
			if leaf.NotAfter.Before(start.Add(d)) || leaf.NotAfter.After(time.Now().Add(d)) {
				t.Fatal("incorrect certificate duration")
			}
			previous = leaf.RawSubjectPublicKeyInfo
		}
	}
	n, err := git(nil, "rev-list", "--count", "HEAD")
	check(t, err)
	if n != "2" {
		t.Fatal("export committed changes")
	}

	// A Talos control plane can exist before it runs Kubernetes or etcd.
	check(t, session.Patch(id("talos", "TalosConfiguration", "control"), spec{"kubernetes": nil, "etcd": nil}))
	patch, err := session.ToDiff()
	check(t, err)
	_, err = git(patch, "apply", "--cached", "-")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Declare a standalone Talos control plane")
	check(t, err)
	caData, leaf, _ := readExport(t, "talosconfig", export("talosconfig", "--duration", "73000d"))
	block, _ := pem.Decode(caData)
	if block == nil {
		t.Fatal("missing Talos CA")
	}
	ca, err := x509.ParseCertificate(block.Bytes)
	check(t, err)
	if !leaf.NotAfter.Equal(ca.NotAfter) {
		t.Fatal("expected issuer to cap the Talos certificate lifetime")
	}
}

func readExport(t *testing.T, command string, data []byte) ([]byte, *x509.Certificate, string) {
	t.Helper()
	if command == "talosconfig" {
		cfg, err := talosconfig.FromBytes(data)
		check(t, err)
		c := cfg.Contexts[cfg.Context]
		if cfg.Context != "prod" || len(cfg.Contexts) != 1 || c == nil || !slices.Equal(c.Endpoints, []string{"10.68.0.2"}) {
			t.Fatal("invalid Talos context or endpoint")
		}
		ca, err := base64.StdEncoding.DecodeString(c.CA)
		check(t, err)
		cert, err := client.CertificateFromConfigContext(c)
		check(t, err)
		if cert == nil {
			t.Fatal("missing Talos credentials")
		}
		return ca, cert.Leaf, string(role.Admin)
	}
	cfg, err := clientcmd.Load(data)
	check(t, err)
	check(t, clientcmd.Validate(*cfg))
	c := cfg.Contexts[cfg.CurrentContext]
	cluster, user := cfg.Clusters[c.Cluster], cfg.AuthInfos[c.AuthInfo]
	if cluster.Server != "https://10.68.0.2:6443" || cluster.TLSServerName != "kubernetes.default.svc" || cluster.InsecureSkipTLSVerify {
		t.Fatal("invalid API endpoint")
	}
	cert, err := tls.X509KeyPair(user.ClientCertificateData, user.ClientKeyData)
	check(t, err)
	return cluster.CertificateAuthorityData, cert.Leaf, "system:masters"
}

// Match wg genkey | age -r ... | base64 -w0, including the newline inside
// the encrypted payload. Do not use the CLI's own credential writer here.
func TestWireGuardPipeline(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	repo(t)
	check(t, initialize())
	identity, err := age.GenerateX25519Identity()
	check(t, err)
	key, err := wgtypes.GeneratePrivateKey()
	check(t, err)
	defer clear(key[:])
	var sealed bytes.Buffer
	writer, err := age.Encrypt(&sealed, identity.Recipient())
	check(t, err)
	_, err = fmt.Fprintln(writer, key.String())
	check(t, err)
	check(t, writer.Close())
	data := fmt.Sprintf(`apiVersion: credentials.chomage.dev/v1
kind: Identity
metadata: {name: sample}
spec: {encryptionMode: none, identity: %s}
---
apiVersion: credentials.chomage.dev/v1
kind: Credential
metadata: {name: sample-key}
spec: {encrypted: %s}
---
apiVersion: networking.chomage.dev/v1
kind: Network
metadata: {name: sample}
spec: {subnet: 10.1.0.0/24}
---
apiVersion: networking.chomage.dev/v1
kind: NetworkMember
metadata: {name: laptop}
spec: {network: sample, address: 10.1.0.1, key: sample-key}
`, identity.String(), base64.StdEncoding.EncodeToString(sealed.Bytes()))
	check(t, os.WriteFile("network.yaml", []byte(data), 0600))
	_, err = git(nil, "add", "network.yaml")
	check(t, err)
	_, err = git(nil, "commit", "-m", "Test WireGuard input")
	check(t, err)
	var stdout bytes.Buffer
	check(t, runCLI([]string{"export", "wireguard", "--member", "laptop"}, nil, &stdout))
	if stdout.String() != "[Interface]\nAddress = 10.1.0.1/32\nPrivateKey = "+key.String()+"\n" {
		t.Fatal("expected only the selected member configuration with the original private key on stdout")
	}
}
