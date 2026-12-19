package talosconfig

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/crypto/ssh"

	"github.com/theking90000/chomage/configuration/intent"
)

type ca struct{ Crt, Key string }

type secrets struct {
	Cluster struct{ ID, Secret string }
	Secrets struct {
		BootstrapToken            string
		SecretboxEncryptionSecret string `yaml:",omitempty"`
		AESCBCEncryptionSecret    string `yaml:",omitempty"`
	}
	TrustdInfo struct{ Token string }
	Certs      struct {
		OS, Etcd, K8s, K8sAggregator ca
		K8sServiceAccount            struct{ Key string }
	}
}

func decodeOne(b []byte, out any) bool {
	if len(b) == 0 || len(b) > limit {
		return false
	}
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	return d.Decode(out) == nil && d.Decode(new(yaml.Node)) == io.EOF
}

var token = regexp.MustCompile(`^[a-z0-9]{6}\.[a-z0-9]{16}$`)

func random32(s string) bool {
	b, err := base64.StdEncoding.Strict().DecodeString(s)
	defer clear(b)
	return err == nil && len(b) == 32 && !bytes.Equal(b, make([]byte, 32))
}

func decodePEM(value string) []byte {
	b, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil || !bytes.HasPrefix(b, []byte("-----BEGIN ")) || bytes.Count(b, []byte("-----BEGIN ")) != 1 {
		return nil
	}
	p, rest := pem.Decode(b)
	if p == nil || len(p.Headers) != 0 || len(bytes.TrimSpace(rest)) != 0 {
		return nil
	}
	clear(p.Bytes)
	return b
}

func (c ca) keyPair() *tls.Certificate {
	cert, key := decodePEM(c.Crt), decodePEM(c.Key)
	defer clear(key)
	p, err := tls.X509KeyPair(cert, key)
	if err != nil || len(p.Certificate) != 1 || p.Leaf == nil {
		return nil
	}
	return &p
}

func (c ca) pair() *x509.Certificate {
	p := c.keyPair()
	if p == nil {
		return nil
	}
	return p.Leaf
}

func parseSecrets(raw []byte) (*secrets, error) {
	return checkedSecrets(raw, map[string]bool{})
}

func checkedSecrets(raw []byte, seen map[string]bool) (*secrets, error) {
	s := new(secrets)
	if !decodeOne(raw, s) || !random32(s.Cluster.ID) || !random32(s.Cluster.Secret) ||
		!token.MatchString(s.TrustdInfo.Token) || !token.MatchString(s.Secrets.BootstrapToken) ||
		(s.Secrets.AESCBCEncryptionSecret == "") == (s.Secrets.SecretboxEncryptionSecret == "") ||
		!random32(s.Secrets.SecretboxEncryptionSecret+s.Secrets.AESCBCEncryptionSecret) {
		return nil, errInput
	}
	now := time.Now()
	for _, issuer := range []ca{s.Certs.OS, s.Certs.Etcd, s.Certs.K8s, s.Certs.K8sAggregator} {
		root := issuer.pair()
		if root == nil || !root.IsCA || root.KeyUsage&x509.KeyUsageCertSign == 0 || !bytes.Equal(root.RawSubject, root.RawIssuer) ||
			root.CheckSignatureFrom(root) != nil || now.Before(root.NotBefore) || !now.Before(root.NotAfter) {
			return nil, errInput
		}
		pub, err := ssh.NewPublicKey(root.PublicKey)
		if err != nil || seen[ssh.FingerprintSHA256(pub)] {
			return nil, errInput
		}
		seen[ssh.FingerprintSHA256(pub)] = true
	}
	key := decodePEM(s.Certs.K8sServiceAccount.Key)
	defer clear(key)
	account, err := ssh.ParsePrivateKey(key)
	if err != nil || seen[ssh.FingerprintSHA256(account.PublicKey())] {
		return nil, errInput
	}
	return s, nil
}

func (s *secrets) excludesSigners(b []byte) bool {
	for _, encoded := range []string{s.Certs.OS.Key, s.Certs.Etcd.Key, s.Certs.K8s.Key, s.Certs.K8sAggregator.Key, s.Certs.K8sServiceAccount.Key} {
		if bytes.Contains(b, []byte(encoded)) {
			return false
		}
	}
	return !bytes.Contains(b, []byte("PRIVATE KEY")) && !bytes.Contains(b, []byte(s.Secrets.SecretboxEncryptionSecret+s.Secrets.AESCBCEncryptionSecret))
}

type client struct {
	Context  string
	Contexts map[string]struct {
		Endpoints    []string
		CA, Crt, Key string
	}
}

func clientSecrets(ctx context.Context, r Request) (*secrets, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.Role != "controlplane" || !intent.Name(r.Name) || !hostAddress(r.Endpoint) ||
		!intent.Version(r.KubernetesVersion) || !strings.HasPrefix(r.KubernetesVersion, "v1.") {
		return nil, errRequest
	}
	return parseSecrets(r.Secrets)
}

// TalosClient issues a fresh administrative client for a control plane from
// the supplied cluster export. It does not configure talosctl or save a file.
// Endpoint must be the verified control plane address, not a TCP-only API VIP.
func TalosClient(ctx context.Context, r Request) ([]byte, error) {
	s, err := clientSecrets(ctx, r)
	if err != nil {
		return nil, err
	}
	return s.talosClient(ctx, r)
}

func (s *secrets) talosClient(ctx context.Context, r Request) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	in, err := r.generator()
	if err != nil {
		return nil, err
	}
	cfg, err := in.Talosconfig()
	if err != nil {
		return nil, errGenerate
	}
	raw, err := cfg.Bytes()
	if err != nil || len(raw) > limit {
		return nil, errGenerate
	}
	defer clear(raw)
	var doc client
	if !decodeOne(raw, &doc) || doc.Context != r.Name || len(doc.Contexts) != 1 || !s.excludesSigners(raw) {
		return nil, errVerify
	}
	entry, ok := doc.Contexts[r.Name]
	if !ok || entry.CA != s.Certs.OS.Crt {
		return nil, errVerify
	}
	leaf := (ca{entry.Crt, entry.Key}).pair()
	if leaf == nil || leaf.IsCA || leaf.KeyUsage&x509.KeyUsageCertSign != 0 ||
		!slices.Equal(leaf.Subject.Organization, []string{"os:admin"}) || !slices.Equal(leaf.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}) {
		return nil, errVerify
	}
	roots := x509.NewCertPool()
	roots.AddCert(s.Certs.OS.pair())
	if _, err = leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return nil, errVerify
	}
	entry.Endpoints = []string{r.Endpoint.String()}
	doc.Contexts[r.Name] = entry
	out, err := yaml.Marshal(doc)
	if err != nil {
		return nil, errVerify
	}
	return out, nil
}
