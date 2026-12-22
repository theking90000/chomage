package talosconfig

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"slices"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

// InitialClients issues the first dedicated operator profiles for a new
// control plane, offline. Both use the same verified control plane IP.
// The public CA fingerprints alone are insufficient to authorize live
// access. The caller must separately authenticate and bind the system UID.
func InitialClients(ctx context.Context, r Request) (trust instance.Trust, talosClient, kubeClient []byte, err error) {
	s, err := clientSecrets(ctx, r)
	if err != nil {
		return instance.Trust{}, nil, nil, err
	}
	osCA, kubeCA := s.Certs.OS.pair(), s.Certs.K8s.keyPair()
	if osCA == nil || kubeCA == nil || kubeCA.Leaf.PublicKeyAlgorithm != x509.ECDSA {
		return instance.Trust{}, nil, nil, errInput
	}
	talos, err := s.talosClient(ctx, r)
	if err != nil {
		return instance.Trust{}, nil, nil, err
	}
	// Talos GenerateAdmin uses system:masters for the installing operator only.
	kube, err := s.kubeClient(r, kubeCA, pkix.Name{CommonName: "admin", Organization: []string{"system:masters"}}, "admin", "default", 365*24*time.Hour)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		clear(talos)
		clear(kube)
		return instance.Trust{}, nil, nil, err
	}
	return instance.Trust{
		TalosCA:      fmt.Sprintf("sha256:%x", sha256.Sum256(osCA.Raw)),
		KubernetesCA: fmt.Sprintf("sha256:%x", sha256.Sum256(kubeCA.Leaf.Raw)),
	}, talos, kube, nil
}

// UserConfig never accepts a caller-selected certificate subject or groups.
// The live declaration UID is the same identity bootstrap binds in RBAC.
func UserConfig(ctx context.Context, r Request, name, uid string, grant coreapi.KubernetesAccess) ([]byte, error) {
	if !coreapi.UUID(uid) || grant.Validate(name) != nil {
		return nil, errInput
	}
	s, err := clientSecrets(ctx, r)
	if err != nil {
		return nil, err
	}
	issuer := s.Certs.K8s.keyPair()
	if issuer == nil || issuer.Leaf.PublicKeyAlgorithm != x509.ECDSA {
		return nil, errInput
	}
	namespace := "default"
	if len(grant.Rules) > 0 {
		namespace = grant.Rules[0].Namespaces[0]
	}
	return s.kubeClient(r, issuer, pkix.Name{CommonName: coreapi.KubernetesUser(uid)}, "access-"+name, namespace, 24*time.Hour)
}

func (s *secrets) kubeClient(r Request, issuer *tls.Certificate, subject pkix.Name, user, namespace string, duration time.Duration) ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, errGenerate
	}
	now := time.Now().UTC().Truncate(time.Second)
	template := &x509.Certificate{
		Subject:     subject,
		NotBefore:   now.Add(-10 * time.Second),
		NotAfter:    now.Add(duration),
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	if template.NotBefore.Before(issuer.Leaf.NotBefore) {
		template.NotBefore = issuer.Leaf.NotBefore
	}
	if template.NotAfter.After(issuer.Leaf.NotAfter) {
		template.NotAfter = issuer.Leaf.NotAfter
	}
	if !template.NotAfter.After(now) || template.NotBefore.After(now) {
		return nil, errInput
	}
	der, err := x509.CreateCertificate(rand.Reader, template, issuer.Leaf, &key.PublicKey, issuer.PrivateKey)
	if err != nil {
		return nil, errGenerate
	}
	private, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, errGenerate
	}
	defer clear(private)
	secret := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: private})
	defer clear(secret)
	credentials := ca{
		Crt: base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		Key: base64.StdEncoding.EncodeToString(secret),
	}
	leaf := credentials.pair()
	if leaf == nil || leaf.IsCA || leaf.Subject.CommonName != subject.CommonName ||
		!slices.Equal(leaf.Subject.Organization, template.Subject.Organization) ||
		leaf.KeyUsage != template.KeyUsage || !slices.Equal(leaf.ExtKeyUsage, template.ExtKeyUsage) ||
		!leaf.NotAfter.Equal(template.NotAfter) || !leaf.NotAfter.After(time.Now()) {
		return nil, errVerify
	}
	roots := x509.NewCertPool()
	roots.AddCert(issuer.Leaf)
	if _, err = leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: template.ExtKeyUsage}); err != nil {
		return nil, errVerify
	}
	name := user + "@" + r.Name
	cluster := object{"certificate-authority-data": s.Certs.K8s.Crt, "server": r.clusterEndpoint()}
	if r.NodeCount > 1 {
		cluster["tls-server-name"] = instance.KubernetesServerName
	}
	doc := object{
		"apiVersion": "v1", "kind": "Config", "current-context": name,
		"clusters": []object{{"name": r.Name, "cluster": cluster}},
		"contexts": []object{{"name": name, "context": object{
			"cluster": r.Name, "namespace": namespace, "user": name,
		}}},
		"users": []object{{"name": name, "user": object{
			"client-certificate-data": credentials.Crt, "client-key-data": credentials.Key,
		}}},
	}
	out, err := yaml.Marshal(doc)
	if err != nil || !s.excludesSigners(out) {
		clear(out)
		return nil, errVerify
	}
	return out, nil
}
