// Package observe discovers platform state with dedicated, pinned credentials.
package observe

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	yamlresources "github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

type talosContext struct {
	Endpoints []string `yaml:"endpoints"`
	Nodes     []string `yaml:"nodes"`
	CA        string   `yaml:"ca"`
	Crt       string   `yaml:"crt"`
	Key       string   `yaml:"key"`
}
type talosFile struct {
	Context  string                  `yaml:"context"`
	Contexts map[string]talosContext `yaml:"contexts"`
}
type kubeFile struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Current    string `yaml:"current-context"`
	Contexts   []struct {
		Name    string `yaml:"name"`
		Context struct {
			Cluster   string `yaml:"cluster"`
			Namespace string `yaml:"namespace"`
			User      string `yaml:"user"`
		} `yaml:"context"`
	} `yaml:"contexts"`
	Clusters []struct {
		Name    string `yaml:"name"`
		Cluster struct {
			CA         string `yaml:"certificate-authority-data"`
			Server     string `yaml:"server"`
			ServerName string `yaml:"tls-server-name,omitempty"`
		} `yaml:"cluster"`
	} `yaml:"clusters"`
	Users []struct {
		Name string `yaml:"name"`
		User struct {
			Certificate string `yaml:"client-certificate-data"`
			Key         string `yaml:"client-key-data"`
		} `yaml:"user"`
	} `yaml:"users"`
}

type connections struct {
	kubernetes func() (*Kubernetes, error)
}
type Access struct {
	native                    *connections
	profiles                  *Profiles
	talosContext, kubeContext string
	talosHub                  string
	talosHash, kubeHash       [32]byte
}

// Profiles holds the dedicated clients issued for one gateway.
type Profiles struct {
	Talos, Kubernetes []byte
}

func (p *Profiles) Clear() {
	if p != nil {
		clear(p.Talos)
		clear(p.Kubernetes)
	}
}

func parseAccess(raw []byte, out any) ([32]byte, error) {
	if len(raw) == 0 || len(raw) > yamlresources.MaxDocument {
		return [32]byte{}, ErrProfile
	}
	d := yaml.NewDecoder(bytes.NewReader(raw))
	d.KnownFields(true)
	if d.Decode(out) != nil || d.Decode(new(yaml.Node)) != io.EOF {
		return [32]byte{}, errors.New("expected a single dedicated profile with embedded certificates")
	}
	return sha256.Sum256(raw), nil
}

func pinned(ca, cert, key, digest string, at time.Time) bool {
	b, err := base64.StdEncoding.DecodeString(ca)
	if err != nil {
		return false
	}
	block, tail := pem.Decode(b)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(tail)) != 0 || fmt.Sprintf("sha256:%x", sha256.Sum256(block.Bytes)) != digest {
		return false
	}
	root, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !root.IsCA {
		return false
	}
	crt, err := base64.StdEncoding.DecodeString(cert)
	if err != nil {
		return false
	}
	private, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		return false
	}
	defer clear(private)
	keyBlock, keyTail := pem.Decode(private)
	certBlock, certTail := pem.Decode(crt)
	if keyBlock == nil || !strings.HasSuffix(keyBlock.Type, "PRIVATE KEY") || len(bytes.TrimSpace(keyTail)) != 0 || certBlock == nil || certBlock.Type != "CERTIFICATE" || len(bytes.TrimSpace(certTail)) != 0 || !bytes.HasPrefix(private, []byte("-----BEGIN ")) || !bytes.HasPrefix(crt, []byte("-----BEGIN CERTIFICATE-----")) {
		return false
	}
	pair, err := tls.X509KeyPair(crt, private)
	if err != nil || pair.Leaf == nil || pair.Leaf.IsCA || pair.Leaf.KeyUsage&x509.KeyUsageCertSign != 0 {
		return false
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	_, err = pair.Leaf.Verify(x509.VerifyOptions{CurrentTime: at, Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	return err == nil
}

// WithProfiles verifies the session pair against the complete desired state.
func WithProfiles(c instance.Config, pair *Profiles) (Access, error) {
	if err := c.Validate(); err != nil {
		return Access{}, err
	}
	return readPair(c, pair)
}

// Recheck prevents an expired or substituted client from inheriting access.
func (a Access) Recheck(c instance.Config) error {
	got, err := WithProfiles(c, a.profiles)
	got.native = a.native
	if err != nil || got != a {
		return ErrProfile
	}
	return nil
}

func readPair(c instance.Config, pair *Profiles) (Access, error) {
	if pair == nil {
		return Access{}, ErrProfile
	}
	a := Access{profiles: pair}
	var t talosFile
	var k kubeFile
	var err error
	a.talosHash, err = parseAccess(pair.Talos, &t)
	if err != nil {
		return Access{}, fmt.Errorf("TALOSCONFIG, %w", err)
	}
	a.kubeHash, err = parseAccess(pair.Kubernetes, &k)
	if err != nil {
		return Access{}, fmt.Errorf("KUBECONFIG, %w", err)
	}
	a, err = verify(c, a, t, k, time.Time{}, time.Time{})
	if err != nil {
		return Access{}, err
	}
	a.native = &connections{kubernetes: sync.OnceValues(func() (*Kubernetes, error) {
		if !a.validKubernetes() {
			return nil, ErrProfile
		}
		return NewKubernetes(pair.Kubernetes)
	})}
	return a, nil
}

// CheckProfiles verifies the pair before use.
// It does not consult the workstation environment or invoke client tools.
func CheckProfiles(c instance.Config, talos, kube []byte) error {
	return CheckProfilesAt(c, talos, kube, time.Time{}, time.Time{})
}

// CheckProfilesAt checks historical credentials before offline reissue. A zero
// time selects the current clock. Live access requires the projected session pair.
func CheckProfilesAt(c instance.Config, talos, kube []byte, talosTime, kubeTime time.Time) error {
	if err := c.ValidateAccess(); err != nil {
		return err
	}
	var t talosFile
	var k kubeFile
	if _, err := parseAccess(talos, &t); err != nil {
		return err
	}
	if _, err := parseAccess(kube, &k); err != nil {
		return err
	}
	_, err := verify(c, Access{}, t, k, talosTime, kubeTime)
	return err
}

func verify(c instance.Config, a Access, t talosFile, k kubeFile, talosTime, kubeTime time.Time) (Access, error) {
	tc, ok := t.Contexts[t.Context]
	if !ok || len(t.Contexts) != 1 || t.Context != c.Cluster.Name || len(tc.Endpoints) == 0 || !pinned(tc.CA, tc.Crt, tc.Key, c.Cluster.Trust.TalosCA, talosTime) {
		return Access{}, errors.New("unexpected or expired Talos context, CA or client certificate")
	}
	endpoint := func(ip string) bool {
		if c.Tunnel != nil {
			return ip != "" && ip == c.NodeAddress(c.Tunnel.Hub)
		}
		return c.UsesAddress(ip)
	}
	for _, ep := range tc.Endpoints {
		if !endpoint(ep) {
			return Access{}, errors.New("Talos endpoint outside inventory")
		}
	}
	for _, node := range tc.Nodes {
		found := false
		for name := range c.Machines {
			if node != "" && c.NodeAddress(name) == node {
				found = true
				break
			}
		}
		if !found {
			return Access{}, errors.New("Talos node outside inventory")
		}
	}
	if k.APIVersion != "v1" || k.Kind != "Config" || len(k.Contexts) != 1 || len(k.Clusters) != 1 || len(k.Users) != 1 {
		return Access{}, errors.New("expected a dedicated single-cluster kubeconfig")
	}
	ctx, cl, user := k.Contexts[0], k.Clusters[0], k.Users[0]
	if k.Current == "" || strings.HasPrefix(k.Current, "-") || ctx.Name != k.Current || cl.Name != c.Cluster.Name || ctx.Context.Cluster != cl.Name || user.Name == "" || ctx.Context.User != user.Name {
		return Access{}, errors.New("Kubernetes context does not match the instance")
	}
	if server := cl.Cluster.ServerName; server != "" && (server != instance.KubernetesServerName || !c.Tunnel.HasManagementPeer()) {
		return Access{}, errors.New("unexpected Kubernetes TLS identity")
	}
	u, err := url.Parse(cl.Cluster.Server)
	if err != nil || u.Scheme != "https" || !endpoint(u.Hostname()) || u.Port() != "6443" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return Access{}, errors.New("Kubernetes endpoint outside inventory")
	}
	if !pinned(cl.Cluster.CA, user.User.Certificate, user.User.Key, c.Cluster.Trust.KubernetesCA, kubeTime) {
		return Access{}, errors.New("unexpected or expired Kubernetes CA or certificate")
	}
	if c.Tunnel != nil {
		hub := c.NodeAddress(c.Tunnel.Hub)
		if len(tc.Endpoints) != 1 || cl.Cluster.Server != "https://"+hub+":6443" {
			return Access{}, errors.New("installed clients must target the enrolled hub address")
		}
		a.talosHub = hub
	}
	a.talosContext = t.Context
	a.kubeContext = k.Current
	return a, nil
}

func (a Access) validKubernetes() bool {
	return a.profiles != nil && sha256.Sum256(a.profiles.Kubernetes) == a.kubeHash
}

// KubernetesConfig returns a verified copy for the native client.
func (a Access) KubernetesConfig() ([]byte, error) {
	if !a.validKubernetes() {
		return nil, ErrProfile
	}
	return bytes.Clone(a.profiles.Kubernetes), nil
}

// TalosClient returns the verified profile bytes. Clear the bytes after use.
func (a Access) TalosClient() (config []byte, context string, err error) {
	if a.profiles == nil || sha256.Sum256(a.profiles.Talos) != a.talosHash {
		return nil, "", ErrProfile
	}
	return bytes.Clone(a.profiles.Talos), a.talosContext, nil
}
