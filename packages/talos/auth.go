package talos

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"github.com/siderolabs/talos/pkg/machinery/role"
)

// ClientTLS issues an in-memory Talos admin client for the cluster selected
// by TalosConfiguration name. serverName is the expected peer name or IP.
// Its lifetime is bounded by the requested duration and the issuer's expiry.
// The caller needs explicit decryption access to the CA signing key, even
// when the target is a worker. The worker never receives this client.
func ClientTLS(ctx context.Context, name, serverName string, lifetime time.Duration) (*tls.Config, error) {
	if serverName == "" || lifetime < time.Second {
		return nil, errors.New("Talos requires a server name and certificate lifetime of at least one second")
	}
	s, err := selectCluster(ctx, name)
	if err != nil {
		return nil, err
	}
	ca := credential{name: s.identity["talosCA"]}
	ca.data, err = ca.resolve(ctx)
	if err != nil {
		return nil, err
	}
	defer clear(ca.data)
	issuer, err := ca.authority()
	if err != nil {
		return nil, err
	}
	defer clear(issuer.Key)
	now := time.Now()
	root, err := issuer.GetCert()
	if err != nil || !root.NotAfter.After(now) {
		return nil, errors.New("invalid Talos client issuer")
	}
	ttl := min(lifetime, root.NotAfter.Sub(now))
	client, err := secrets.NewAdminCertificateAndKey(now, issuer, role.MakeSet(role.Admin), ttl)
	if err != nil {
		return nil, errors.New("cannot issue Talos client certificate")
	}
	defer clear(client.Key)
	pair, err := tls.X509KeyPair(client.Crt, client.Key)
	if err != nil || pair.Leaf == nil {
		return nil, errors.New("invalid Talos client certificate")
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	if _, err = pair.Leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return nil, errors.New("cannot verify issued Talos client certificate")
	}
	if err := s.recheck(ctx, &ca); err != nil {
		return nil, err
	}
	return &tls.Config{ServerName: serverName, RootCAs: roots, Certificates: []tls.Certificate{pair}}, nil
}
