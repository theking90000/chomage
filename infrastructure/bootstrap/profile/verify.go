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

func authority(c intent.Config) []byte {
	var remote string
	if c.GitOps != nil {
		remote = c.GitOps.Repository
	}
	data, _ := json.Marshal(struct {
		Name   string
		Trust  intent.Trust
		Remote string
	}{c.Cluster.Name, c.Cluster.Trust, remote})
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

func (cert issuer) valid(digest string) bool {
	crt, err := base64.StdEncoding.DecodeString(cert.Crt)
	if err != nil {
		return false
	}
	key, err := base64.StdEncoding.DecodeString(cert.Key)
	if err != nil {
		return false
	}
	defer clear(key)
	pair, err := tls.X509KeyPair(crt, key)
	if err != nil || len(pair.Certificate) != 1 || pair.Leaf == nil {
		return false
	}
	ca := pair.Leaf
	now := time.Now()
	if !ca.IsCA || ca.KeyUsage&x509.KeyUsageCertSign == 0 || ca.CheckSignatureFrom(ca) != nil || now.Before(ca.NotBefore) || !now.Before(ca.NotAfter) {
		return false
	}
	return digest == "" || fmt.Sprintf("sha256:%x", sha256.Sum256(ca.Raw)) == digest
}

func signers(c intent.Config, data []byte) error {
	invalid := errors.New("expected a complete Talos secrets export with valid signers matching both trust anchors")
	if err := c.Validate(); err != nil {
		return invalid
	}
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	var s talosSecrets
	if d.Decode(&s) != nil || d.Decode(new(any)) != io.EOF || s.Cluster.ID == "" || s.Cluster.Secret == "" || s.TrustdInfo.Token == "" || s.Secrets.BootstrapToken == "" || (s.Secrets.SecretboxEncryptionSecret == "") == (s.Secrets.AESCBCEncryptionSecret == "") {
		return invalid
	}
	if !s.Certs.OS.valid(c.Cluster.Trust.TalosCA) || !s.Certs.K8s.valid(c.Cluster.Trust.KubernetesCA) || !s.Certs.Etcd.valid("") || !s.Certs.K8sAggregator.valid("") {
		return invalid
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
	if _, err = ssh.ParseRawPrivateKey(key); err != nil {
		return invalid
	}
	return nil
}

func policy(sops []byte) ([]byte, error) {
	id, err := age.ParseX25519Identity(strings.TrimSpace(string(sops)))
	if err != nil {
		return nil, errors.New("missing or invalid SOPS identity")
	}
	return fmt.Appendf(nil, "creation_rules:\n  - path_regex: '^secrets/.*\\.sops\\.(yaml|json)$'\n    age: '%s'\n", id.Recipient().String()), nil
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
	if !bytes.Equal(authority(c), files["authority.json"]) {
		return errors.New("recovery credentials belong to a different trust domain or repository")
	}
	if _, err := policy(files["sops.agekey"]); err != nil {
		return err
	}
	if files["talosconfig"] != nil || files["kubeconfig"] != nil {
		if err := observe.CheckProfiles(c, files["talosconfig"], files["kubeconfig"]); err != nil {
			return err
		}
	}
	if files["talos-secrets.yaml"] != nil {
		if err := signers(c, files["talos-secrets.yaml"]); err != nil {
			return err
		}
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
