package profile

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/recovery"
)

// Reissued identifies the clients that changed and the earliest expiry of the
// resulting pair. An unexpired client is retained byte for byte.
type Reissued struct {
	Talos, Kubernetes bool
	Expires           time.Time
}

var (
	errOriginal = errors.New("expected a historically valid dedicated client signed directly by its pinned CA with standard unambiguous client roles")
	errRenewal  = errors.New("unable to issue and verify a short-lived client certificate")
)

// Reissue is an explicit offline operation. It never writes to the checkout,
// installs signing authorities, changes active credentials or contacts a cluster.
// The caller supplies a new absolute destination outside the checkout for
// the platform pair and the original operational profile.
func Reissue(ctx context.Context, root, destination string) (Reissued, error) {
	if err := ctx.Err(); err != nil {
		return Reissued{}, err
	}
	if !filepath.IsAbs(destination) || filepath.Clean(destination) != destination || outside(root, destination) != nil {
		return Reissued{}, errors.New("use a new absolute directory outside the checkout without symbolic links")
	}
	if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
		return Reissued{}, errors.New("choose a fresh destination for the temporary credentials")
	}
	c, err := config(root)
	if err != nil {
		return Reissued{}, err
	}
	_, files, err := openArchive(root, c, "", false)
	if err != nil {
		return Reissued{}, err
	}
	defer wipe(files)
	c, err = accessConfig(c, files)
	if err != nil {
		return Reissued{}, err
	}

	// This command already represents an explicit request to reissue.
	result, err := renewClients(ctx, c, files, func(Reissued) bool { return true })
	if err != nil {
		return Reissued{}, err
	}
	if err = recovery.Install(destination, privateProfile(files)); err != nil {
		return Reissued{}, err
	}
	return result, nil
}

// renewClients takes the caller's private, decrypted archive. It replaces
// only expired entries. The caller must wipe the archive even on failure.
func renewClients(ctx context.Context, c intent.Config, files map[string][]byte, authorize func(Reissued) bool) (Reissued, error) {
	pending := map[string][]byte{}
	result, err := stageClients(ctx, c, files, pending, authorize)
	if err != nil {
		wipe(pending)
		return Reissued{}, err
	}
	for name, next := range pending {
		clear(files[name])
		files[name] = next
	}
	return result, nil
}

// stageClients checks the archived pair without changing it. The caller
// owns pending, including any partial result if signing fails.
func stageClients(ctx context.Context, c intent.Config, files, pending map[string][]byte, authorize func(Reissued) bool) (Reissued, error) {
	now := time.Now().UTC().Truncate(time.Second)
	t, k, err := checkedPair(c, files, now)
	if err != nil {
		return Reissued{}, err
	}
	if !t.expired && !k.expired {
		if c.NeedsInstallation() {
			return Reissued{}, validateClients(c, files)
		}
		return Reissued{}, errors.New("both clients are current, use ordinary recovery")
	}
	if err = ctx.Err(); err != nil {
		return Reissued{}, err
	}
	result := Reissued{Talos: t.expired, Kubernetes: k.expired, Expires: earlier(t.expires(now), k.expires(now))}
	approved := authorize != nil && authorize(result)
	if err = ctx.Err(); err != nil {
		return Reissued{}, err
	}
	if !approved {
		return Reissued{}, errors.New("temporary client certificates require explicit approval")
	}
	candidate := maps.Clone(files)
	for _, entry := range []struct {
		name   string
		client *archivedClient
	}{{"talosconfig", t}, {"kubeconfig", k}} {
		if err = ctx.Err(); err != nil {
			return Reissued{}, err
		}
		if !time.Now().Before(result.Expires) {
			return Reissued{}, errRenewal
		}
		if !entry.client.expired {
			continue
		}
		fresh, e := entry.client.issue(now)
		if e != nil {
			return Reissued{}, e
		}
		pending[entry.name] = fresh
		candidate[entry.name] = fresh
	}
	if err = validateClients(c, candidate); err != nil {
		return Reissued{}, errRenewal
	}
	if err = ctx.Err(); err != nil {
		return Reissued{}, err
	}
	return result, nil
}

// checkedPair authenticates the archived clients, including expired ones,
// without issuing replacements or changing either resource.
func checkedPair(c intent.Config, files map[string][]byte, now time.Time) (*archivedClient, *archivedClient, error) {
	// openKeySet already checked the complete strict secrets export and its
	// current validity. The two signers below are used only inside this call.
	var export talosSecrets
	if len(files["talos-secrets.yaml"]) == 0 || yaml.Unmarshal(files["talos-secrets.yaml"], &export) != nil {
		return nil, nil, errors.New("reissue requires the original Talos signing export in the encrypted bundle")
	}
	talosCA := export.Certs.OS.signingPair(c.Cluster.Trust.TalosCA)
	kubeCA := export.Certs.K8s.signingPair(c.Cluster.Trust.KubernetesCA)
	if talosCA == nil || kubeCA == nil || bytes.Equal(talosCA.Leaf.RawSubjectPublicKeyInfo, kubeCA.Leaf.RawSubjectPublicKeyInfo) {
		return nil, nil, errors.New("two independent current signers matching the pinned CAs are required")
	}
	t, err := originalClient(files["talosconfig"], talosCA, c.Cluster.Name, true, now)
	if err != nil {
		return nil, nil, err
	}
	k, err := originalClient(files["kubeconfig"], kubeCA, c.Cluster.Name, false, now)
	if err != nil {
		return nil, nil, err
	}
	for _, client := range []*archivedClient{t, k} {
		for _, issuer := range []*tls.Certificate{talosCA, kubeCA} {
			if bytes.Equal(client.leaf.RawSubjectPublicKeyInfo, issuer.Leaf.RawSubjectPublicKeyInfo) {
				return nil, nil, errOriginal
			}
		}
	}
	// Imported operational profiles may have separate validity windows.
	// Installation clients were enrolled together by InitialClients.
	if c.Cluster.Trust.SystemUID == "" || c.Cluster.Trust.Pending != "" {
		at, ok := installationPair(c, t, k, &export)
		if !ok {
			return nil, nil, errOriginal
		}
		t.verifyAt, k.verifyAt = at, at
	}
	if err = observe.CheckProfilesAt(c, t.input, k.input, t.verifyAt, k.verifyAt); err != nil {
		return nil, nil, err
	}
	return t, k, nil
}

type archivedClient struct {
	input     []byte
	doc       yaml.Node
	cert, key *yaml.Node
	leaf      *x509.Certificate
	ca        *tls.Certificate
	verifyAt  time.Time
	expired   bool
}

// Reject aliases and merge keys so changing a value cannot change a different
// part of the profile. The strict profile decoder validates the full schema.
func directValues(n *yaml.Node, depth int) bool {
	if depth > 12 || n.Anchor != "" || n.Alias != nil || n.Style&yaml.TaggedStyle != 0 || n.Tag == "!!merge" {
		return false
	}
	for _, child := range n.Content {
		if !directValues(child, depth+1) {
			return false
		}
	}
	return true
}

func field(n *yaml.Node, name string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == name {
			return n.Content[i+1]
		}
	}
	return nil
}

func originalClient(input []byte, ca *tls.Certificate, name string, talos bool, now time.Time) (*archivedClient, error) {
	v := &archivedClient{input: input, ca: ca, verifyAt: now}
	if yaml.Unmarshal(input, &v.doc) != nil || len(v.doc.Content) != 1 || !directValues(&v.doc, 0) {
		return nil, errOriginal
	}
	root := v.doc.Content[0]
	if talos {
		data := field(field(root, "contexts"), name)
		v.cert, v.key = field(data, "crt"), field(data, "key")
	} else {
		users := field(root, "users")
		if users == nil || users.Kind != yaml.SequenceNode || len(users.Content) != 1 {
			return nil, errOriginal
		}
		data := field(users.Content[0], "user")
		v.cert, v.key = field(data, "client-certificate-data"), field(data, "client-key-data")
	}
	if v.cert == nil || v.key == nil || v.cert.Tag != "!!str" || v.key.Tag != "!!str" {
		return nil, errOriginal
	}
	crt, err := base64.StdEncoding.DecodeString(v.cert.Value)
	if err != nil || !oneBlock(crt, "CERTIFICATE") {
		return nil, errOriginal
	}
	block, _ := pem.Decode(crt)
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !standardClient(leaf, talos) || leaf.CheckSignatureFrom(ca.Leaf) != nil ||
		!bytes.Equal(leaf.RawIssuer, ca.Leaf.RawSubject) || now.Before(leaf.NotBefore) || !leaf.NotAfter.After(leaf.NotBefore) {
		return nil, errOriginal
	}
	v.leaf = leaf
	v.expired = !now.Before(leaf.NotAfter)
	if v.expired {
		start := leaf.NotBefore
		if ca.Leaf.NotBefore.After(start) {
			start = ca.Leaf.NotBefore
		}
		if !leaf.NotAfter.After(start) {
			return nil, errOriginal
		}
		v.verifyAt = start.Add(leaf.NotAfter.Sub(start) / 2)
	}
	return v, nil
}

func standardClient(c *x509.Certificate, talos bool) bool {
	if c.IsCA || (c.KeyUsage != x509.KeyUsageDigitalSignature && c.KeyUsage != x509.KeyUsageDigitalSignature|x509.KeyUsageKeyEncipherment) ||
		len(c.ExtKeyUsage) != 1 || c.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth || len(c.UnknownExtKeyUsage) != 0 {
		return false
	}
	// Never silently drop additional constraints, identities or permission
	// extensions when issuing the replacement certificate.
	for _, ext := range c.Extensions {
		switch ext.Id.String() {
		case "2.5.29.14", "2.5.29.15", "2.5.29.19", "2.5.29.35", "2.5.29.37":
		default:
			return false
		}
	}
	cn := 0
	for _, attr := range c.Subject.Names {
		value, ok := attr.Value.(string)
		if !ok || value == "" || value != strings.TrimSpace(value) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return false
		}
		switch attr.Type.String() {
		case "2.5.4.3":
			cn++
		case "2.5.4.10":
			if talos && (!strings.HasPrefix(value, "os:") || len(value) <= 3) {
				return false
			}
		default:
			return false
		}
	}
	if talos {
		return cn <= 1 && len(c.Subject.Organization) > 0
	}
	return cn == 1
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (v *archivedClient) expires(now time.Time) time.Time {
	if !v.expired {
		return v.leaf.NotAfter
	}
	return earlier(v.ca.Leaf.NotAfter, now.Add(min(24*time.Hour, v.leaf.NotAfter.Sub(v.leaf.NotBefore))))
}

func (v *archivedClient) issue(now time.Time) ([]byte, error) {
	expiry := v.expires(now)
	if !v.expired || !expiry.After(now) {
		return nil, errRenewal
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, errRenewal
	}
	defer clear(key)
	// Preserve the exact signed subject, including all groups. The replacement
	// needs only signatures and client authentication. The standard library
	// supplies a fresh random serial number.
	template := &x509.Certificate{
		RawSubject: v.leaf.RawSubject,
		NotBefore:  now, NotAfter: expiry,
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, v.ca.Leaf, pub, v.ca.PrivateKey)
	if err != nil {
		return nil, errRenewal
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, errRenewal
	}
	defer clear(der)
	private := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	defer clear(private)
	v.cert.SetString(base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})))
	v.key.SetString(base64.StdEncoding.EncodeToString(private))
	data, err := yaml.Marshal(&v.doc)
	if err != nil {
		return nil, errRenewal
	}
	return data, nil
}
