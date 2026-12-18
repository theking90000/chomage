package profile

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"filippo.io/age"
	"go.yaml.in/yaml/v3"
	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/recovery"
)

// authority preserves the original encrypted format solely for legacy instances.
func authority(c intent.Config) []byte {
	var remote string
	if c.GitOps != nil {
		remote = c.GitOps.Repository
	}
	// During installation bind all inputs that can affect a disk write. Once
	// the system UID is known, the ordinary editable inventory takes over.
	var target string
	if c.Cluster.Trust.Pending != "" {
		b, _ := json.Marshal(struct {
			Cluster  intent.Cluster
			Machines map[string]intent.Machine
		}{c.Cluster, c.Machines})
		target = fmt.Sprintf("sha256:%x", sha256.Sum256(b))
	}
	// An optional Tunnel can be declared after init. Once enrolled, bind
	// the public topology even after installation has reached readiness.
	var tunnel string
	if c.Tunnel != nil && c.Cluster.Trust != (intent.Trust{}) {
		b, _ := json.Marshal(c.Tunnel)
		tunnel = fmt.Sprintf("sha256:%x", sha256.Sum256(b))
	}
	data, _ := json.Marshal(struct {
		Name   string
		Trust  intent.Trust
		Remote string
		Target string `json:",omitempty"`
		Tunnel string `json:",omitempty"`
	}{c.Cluster.Name, c.Cluster.Trust, remote, target, tunnel})
	return data
}

type issuer struct {
	Crt string
	Key string
}

// Match the strictly scoped output of talosctl gen secrets. A machine config
// can include wipe directives and is never accepted as a recovery asset.
type talosSecrets struct {
	Cluster struct {
		ID     string
		Secret string
	}
	Secrets struct {
		BootstrapToken            string
		SecretboxEncryptionSecret string
		AESCBCEncryptionSecret    string
	}
	TrustdInfo struct {
		Token string
	}
	Certs struct {
		Etcd              issuer
		K8s               issuer
		K8sAggregator     issuer
		K8sServiceAccount struct{ Key string }
		OS                issuer
	}
}

func (cert issuer) signingPair(digest string) *tls.Certificate {
	crt, err := base64.StdEncoding.DecodeString(cert.Crt)
	if err != nil {
		return nil
	}
	key, err := base64.StdEncoding.DecodeString(cert.Key)
	if err != nil {
		return nil
	}
	defer clear(key)
	if !oneBlock(crt, "CERTIFICATE") || !oneBlock(key, "PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY", "ED25519 PRIVATE KEY") {
		return nil
	}
	pair, err := tls.X509KeyPair(crt, key)
	if err != nil || len(pair.Certificate) != 1 || pair.Leaf == nil {
		return nil
	}
	ca := pair.Leaf
	now := time.Now()
	if !ca.IsCA || ca.KeyUsage&x509.KeyUsageCertSign == 0 || !bytes.Equal(ca.RawSubject, ca.RawIssuer) || ca.CheckSignatureFrom(ca) != nil || now.Before(ca.NotBefore) || !now.Before(ca.NotAfter) {
		return nil
	}
	if digest != "" && fmt.Sprintf("sha256:%x", sha256.Sum256(ca.Raw)) != digest {
		return nil
	}
	return &pair
}

func oneBlock(b []byte, types ...string) bool {
	block, tail := pem.Decode(b)
	if block == nil || len(block.Headers) != 0 || len(bytes.TrimSpace(tail)) != 0 ||
		!bytes.HasPrefix(b, []byte("-----BEGIN ")) || bytes.Count(b, []byte("-----BEGIN ")) != 1 {
		return false
	}
	defer clear(block.Bytes)
	for _, name := range types {
		if block.Type == name {
			return true
		}
	}
	return false
}

func signers(c intent.Config, files map[string][]byte, operational map[string]bool) error {
	invalid := errors.New("expected a complete Talos secrets export with valid signers matching both trust anchors")
	if c.Cluster.Trust == (intent.Trust{}) {
		if _, err := intent.Split(c); err != nil {
			return invalid
		}
	} else if err := c.ValidateCredentials(); err != nil {
		return invalid
	}
	d := yaml.NewDecoder(bytes.NewReader(files["talos-secrets.yaml"]))
	d.KnownFields(true)
	var s talosSecrets
	if d.Decode(&s) != nil || d.Decode(new(any)) != io.EOF || s.Cluster.ID == "" || s.Cluster.Secret == "" || s.TrustdInfo.Token == "" || s.Secrets.BootstrapToken == "" || (s.Secrets.SecretboxEncryptionSecret == "") == (s.Secrets.AESCBCEncryptionSecret == "") {
		return invalid
	}
	// A signer encoded as an SSH key would otherwise escape through the
	// normal operational profile even when the secrets export is excluded.
	for _, entry := range []struct {
		cert issuer
		pin  string
	}{
		{s.Certs.OS, c.Cluster.Trust.TalosCA}, {s.Certs.K8s, c.Cluster.Trust.KubernetesCA},
		{s.Certs.Etcd, ""}, {s.Certs.K8sAggregator, ""},
	} {
		pair := entry.cert.signingPair(entry.pin)
		if pair == nil {
			return invalid
		}
		public, err := ssh.NewPublicKey(pair.Leaf.PublicKey)
		if err != nil || operational[ssh.FingerprintSHA256(public)] {
			return invalid
		}
	}
	key, err := base64.StdEncoding.DecodeString(s.Certs.K8sServiceAccount.Key)
	if err != nil {
		return invalid
	}
	defer clear(key)
	p, rest := pem.Decode(key)
	if p == nil || len(bytes.TrimSpace(rest)) != 0 {
		return invalid
	}
	account, err := ssh.ParsePrivateKey(key)
	if err != nil || operational[ssh.FingerprintSHA256(account.PublicKey())] {
		return invalid
	}
	// Detect a copied export or private PEM in any operational asset.
	output := privateProfile(files)
	for _, value := range []string{s.Certs.OS.Key, s.Certs.K8s.Key, s.Certs.Etcd.Key, s.Certs.K8sAggregator.Key, s.Certs.K8sServiceAccount.Key} {
		raw, _ := base64.StdEncoding.DecodeString(value)
		defer clear(raw)
		for _, data := range output {
			if bytes.Contains(data, raw) || bytes.Contains(data, []byte(value)) {
				return invalid
			}
		}
	}
	return nil
}

// Keep the profile dedicated, including the public half. An SSH agent is
// never used to fill in missing material.
func matchSSH(key, public []byte) bool {
	block, tail := pem.Decode(key)
	if block == nil || block.Type != "OPENSSH PRIVATE KEY" || len(bytes.TrimSpace(tail)) != 0 || !bytes.HasPrefix(key, []byte("-----BEGIN OPENSSH PRIVATE KEY-----")) {
		return false
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil || signer.PublicKey().Type() != ssh.KeyAlgoED25519 {
		return false
	}
	pub, _, opts, rest, err := ssh.ParseAuthorizedKey(public)
	return err == nil && len(opts) == 0 && len(rest) == 0 && bytes.Equal(pub.Marshal(), signer.PublicKey().Marshal())
}
func matchHost(host string, data []byte) bool {
	fields := strings.Fields(string(data))
	if len(fields) != 3 || fields[0] != host || fields[1] != ssh.KeyAlgoED25519 {
		return false
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(strings.Join(fields[1:], " ")))
	return err == nil && key.Type() == ssh.KeyAlgoED25519 && (host != "github.com" || ssh.FingerprintSHA256(key) == "SHA256:+DiY3wvvV6TuJJhbpZisF/zLDA0zPMSvHdkr4UvCOqU")
}

func validate(c intent.Config, files map[string][]byte) error {
	if err := validateCustody(c, files); err != nil {
		return err
	}
	return validateClients(c, files)
}

func validateClients(c intent.Config, files map[string][]byte) error {
	if files["talosconfig"] != nil || files["kubeconfig"] != nil {
		if c.Cluster.Trust == (intent.Trust{}) {
			if err := archivedAccess(c, files); err != nil {
				return err
			}
		}
		c, err := accessConfig(c, files)
		if err != nil {
			return err
		}
		return observe.CheckProfiles(c, files["talosconfig"], files["kubeconfig"])
	}
	return nil
}

func validateCustody(c intent.Config, files map[string][]byte) error {
	if !owns(c, files) {
		return errOwner
	}
	if err := checkTunnel(c, files); err != nil {
		return err
	}
	if _, err := age.ParseX25519Identity(strings.TrimSpace(string(files["sops.agekey"]))); err != nil {
		return errors.New("invalid SOPS identity")
	}
	seen := map[string]bool{}
	for _, key := range []string{"flux", "git-writer", "dashboard-writer", "ssh"} {
		if files[key] == nil && files[key+".pub"] == nil {
			continue
		}
		if !matchSSH(files[key], files[key+".pub"]) {
			return errors.New("invalid or mismatched SSH key pair")
		}
		pub, _, _, _, _ := ssh.ParseAuthorizedKey(files[key+".pub"])
		id := ssh.FingerprintSHA256(pub)
		if seen[id] {
			return errors.New("each SSH role requires a separate identity")
		}
		seen[id] = true
	}
	if files["known_hosts"] != nil && (c.GitOps == nil || !matchHost(c.GitOps.Host(), files["known_hosts"])) {
		return errors.New("invalid pinned Git SSH host key")
	}
	if files["talos-secrets.yaml"] != nil {
		return signers(c, files, seen)
	}
	return nil
}

// A copied operational key must never be able to unlock cluster signers.
func separate(k lockbox, files map[string][]byte) error {
	recipient, ok := k.recipient.(fmt.Stringer)
	if !ok {
		return nil
	} // A symmetric passphrase has no public key.
	for _, name := range []string{"sops.agekey", "flux", "git-writer", "dashboard-writer", "ssh"} {
		if files[name] == nil {
			continue
		}
		id, err := recovery.Identity(files[name])
		if err != nil {
			return errors.New("invalid operational key")
		}
		public, err := recovery.Recipient(id)
		r, ok := public.(fmt.Stringer)
		if err != nil || !ok || r.String() == recipient.String() {
			return errors.New("the recovery key must be independent of all operational keys")
		}
	}
	return nil
}
