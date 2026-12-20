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

	"github.com/theking90000/chomage/configuration/intent"
)

// InitialClients issues the first dedicated operator profiles for a new
// control plane, offline. Both use the same verified control plane IP.
// The public CA fingerprints alone are insufficient to authorize live
// access. The caller must separately authenticate and bind the system UID.
func InitialClients(ctx context.Context, r Request) (trust intent.Trust, talosClient, kubeClient []byte, err error) {
	s, err := clientSecrets(ctx, r)
	if err != nil {
		return intent.Trust{}, nil, nil, err
	}
	osCA, kubeCA := s.Certs.OS.pair(), s.Certs.K8s.keyPair()
	if osCA == nil || kubeCA == nil || kubeCA.Leaf.PublicKeyAlgorithm != x509.ECDSA {
		return intent.Trust{}, nil, nil, errInput
	}
	talos, err := s.talosClient(ctx, r)
	if err != nil {
		return intent.Trust{}, nil, nil, err
	}
	kube, err := s.kubeAdmin(r, kubeCA)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		clear(talos)
		clear(kube)
		return intent.Trust{}, nil, nil, err
	}
	return intent.Trust{
		TalosCA:      fmt.Sprintf("sha256:%x", sha256.Sum256(osCA.Raw)),
		KubernetesCA: fmt.Sprintf("sha256:%x", sha256.Sum256(kubeCA.Leaf.Raw)),
	}, talos, kube, nil
}

// Talos v1.14.8 GenerateAdmin uses admin@<cluster> and the default
// system:masters group. This client is for the installing operator only.
// https://github.com/siderolabs/talos/blob/v1.14.8/pkg/kubeconfig/generate.go
func (s *secrets) kubeAdmin(r Request, issuer *tls.Certificate) ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, errGenerate
	}
	now := time.Now().UTC().Truncate(time.Second)
	template := &x509.Certificate{
		Subject:     pkix.Name{CommonName: "admin", Organization: []string{"system:masters"}},
		NotBefore:   now.Add(-10 * time.Second),
		NotAfter:    now.Add(365 * 24 * time.Hour),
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
	if leaf == nil || leaf.IsCA || leaf.Subject.CommonName != "admin" ||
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
	name := "admin@" + r.Name
	cluster := object{"certificate-authority-data": s.Certs.K8s.Crt, "server": r.clusterEndpoint()}
	if r.NodeCount > 1 {
		cluster["tls-server-name"] = intent.KubernetesServerName
	}
	doc := object{
		"apiVersion": "v1", "kind": "Config", "current-context": name,
		"clusters": []object{{"name": r.Name, "cluster": cluster}},
		"contexts": []object{{"name": name, "context": object{
			"cluster": r.Name, "namespace": "default", "user": name,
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
