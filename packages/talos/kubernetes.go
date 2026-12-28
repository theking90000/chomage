package talos

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"time"

	kubernetes "github.com/theking90000/chomage/packages/kubernetes/config"
)

// KubernetesClientTLS issues an in-memory admin identity from certs.k8s in
// the named KubernetesConfiguration. Only the leaf key leaves this function.
func KubernetesClientTLS(ctx context.Context, name string, lifetime time.Duration) (*tls.Config, error) {
	if lifetime < time.Second {
		return nil, errors.New("Kubernetes requires a certificate lifetime of at least one second")
	}
	spec, rev, err := kubernetes.Current(ctx, name)
	if err != nil {
		return nil, err
	}
	bundle := credential{name: spec.Credentials}
	bundle.data, err = bundle.resolve(ctx)
	if err != nil {
		return nil, err
	}
	defer clear(bundle.data)
	var k kubernetesBundle
	defer k.clear()
	if !k.load(bundle.data) {
		return nil, fmt.Errorf("invalid Kubernetes bundle in Credential %s", bundle.name)
	}
	issuer, err := tls.X509KeyPair(k.Certs.K8s.Crt, k.Certs.K8s.Key)
	if err != nil || !validCA(issuer.Leaf) {
		return nil, fmt.Errorf("invalid Kubernetes CA in Credential %s", bundle.name)
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, errors.New("cannot generate Kubernetes client key")
	}
	now := time.Now().UTC().Truncate(time.Second)
	leaf := &x509.Certificate{
		Subject:     pkix.Name{CommonName: "admin", Organization: []string{"system:masters"}},
		NotBefore:   now.Add(-10 * time.Second),
		NotAfter:    now.Add(lifetime),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	if leaf.NotBefore.Before(issuer.Leaf.NotBefore) {
		leaf.NotBefore = issuer.Leaf.NotBefore
	}
	if leaf.NotAfter.After(issuer.Leaf.NotAfter) {
		leaf.NotAfter = issuer.Leaf.NotAfter
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, issuer.Leaf, &key.PublicKey, issuer.PrivateKey)
	if err != nil {
		return nil, errors.New("cannot issue Kubernetes client certificate")
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, errors.New("invalid Kubernetes client certificate")
	}
	roots := x509.NewCertPool()
	roots.AddCert(issuer.Leaf)
	if _, err = cert.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: leaf.ExtKeyUsage}); err != nil {
		return nil, errors.New("cannot verify Kubernetes client certificate")
	}
	if err = bundle.recheck(ctx); err != nil {
		return nil, err
	}
	if err = rev.Recheck(ctx); err != nil {
		return nil, err
	}
	return &tls.Config{
		ServerName:   "kubernetes.default.svc",
		RootCAs:      roots,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key, Leaf: cert}},
	}, nil
}
