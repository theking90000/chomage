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
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/host"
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
	talosPath, kubePath       string
	talosContext, kubeContext string
	talosHub                  string
	talosHash, kubeHash       [32]byte
}

func credential(path string) ([]byte, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("expected an absolute path to a dedicated profile")
	}
	if b, ok := host.Memory(path); ok {
		if len(b) == 0 || len(b) > intent.MaxDocument {
			clear(b)
			return nil, ErrProfile
		}
		return b, nil
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("dedicated credential file unavailable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("expected a private regular file (0600 or 0400)")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(stat.Uid) != uint64(os.Geteuid()) {
		return nil, errors.New("unexpected credential file owner")
	}
	b, err := io.ReadAll(io.LimitReader(f, intent.MaxDocument+1))
	if err != nil || len(b) > intent.MaxDocument {
		clear(b)
		return nil, errors.New("cannot read credential file")
	}
	return b, nil
}

func readAccess(path string, out any) ([32]byte, error) {
	raw, err := credential(path)
	if err != nil {
		return [32]byte{}, err
	}
	defer clear(raw)
	return parseAccess(raw, out)
}

func parseAccess(raw []byte, out any) ([32]byte, error) {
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

// InDirectory uses only this operator session's projected pair.
func InDirectory(c intent.Config, dir string) (Access, error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return Access{}, ErrProfile
	}
	return atPaths(c, filepath.Join(dir, "talosconfig"), filepath.Join(dir, "kubeconfig"))
}

// Recheck prevents an expired or substituted client from inheriting access.
func (a Access) Recheck(c intent.Config) error {
	got, err := atPaths(c, a.talosPath, a.kubePath)
	got.native = a.native
	if err != nil || got != a {
		return ErrProfile
	}
	return nil
}

func atPaths(c intent.Config, talos, kube string) (Access, error) {
	if err := c.Validate(); err != nil {
		return Access{}, err
	}
	return readPair(c, talos, kube)
}

func readPair(c intent.Config, talos, kube string) (Access, error) {
	var a Access
	var t talosFile
	var k kubeFile
	var err error
	a.talosPath, a.kubePath = talos, kube
	a.talosHash, err = readAccess(a.talosPath, &t)
	if err != nil {
		return Access{}, fmt.Errorf("TALOSCONFIG, %w", err)
	}
	a.kubeHash, err = readAccess(a.kubePath, &k)
	if err != nil {
		return Access{}, fmt.Errorf("KUBECONFIG, %w", err)
	}
	a, err = verify(c, a, t, k, time.Time{}, time.Time{})
	if err != nil {
		return Access{}, err
	}
	a.native = &connections{kubernetes: sync.OnceValues(func() (*Kubernetes, error) {
		raw, e := credential(kube)
		defer clear(raw)
		if e != nil || sha256.Sum256(raw) != a.kubeHash {
			return nil, ErrProfile
		}
		return NewKubernetes(raw)
	})}
	return a, nil
}

// CheckProfiles verifies the pair before any recovered bytes reach disk.
// It does not consult the workstation environment or invoke client tools.
func CheckProfiles(c intent.Config, talos, kube []byte) error {
	return CheckProfilesAt(c, talos, kube, time.Time{}, time.Time{})
}

// CheckProfilesAt checks historical credentials before offline reissue. A zero
// time selects the current clock. Live access requires the projected session pair.
func CheckProfilesAt(c intent.Config, talos, kube []byte, talosTime, kubeTime time.Time) error {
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

func verify(c intent.Config, a Access, t talosFile, k kubeFile, talosTime, kubeTime time.Time) (Access, error) {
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
	if server := cl.Cluster.ServerName; server != "" && (server != intent.KubernetesServerName || !c.Tunnel.HasManagementPeer()) {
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

// KubernetesProfile returns only the location and selected context after
// confirming that the dedicated file still matches the verified credential.
func (a Access) KubernetesProfile() (path, context string, err error) {
	b, e := credential(a.kubePath)
	defer clear(b)
	if e != nil || sha256.Sum256(b) != a.kubeHash {
		return "", "", ErrProfile
	}
	return a.kubePath, a.kubeContext, nil
}

// TalosClient returns the verified profile bytes. Clear the bytes after use.
func (a Access) TalosClient() (config []byte, context string, err error) {
	b, err := credential(a.talosPath)
	if err != nil || sha256.Sum256(b) != a.talosHash {
		clear(b)
		return nil, "", ErrProfile
	}
	return b, a.talosContext, nil
}
