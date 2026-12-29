package talos

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"

	"github.com/siderolabs/talos/pkg/machinery/constants"
)

// MaintenanceTLS probes a connection through the trusted management network.
// A nil config means the cluster CA verified the server. Only a Talos
// maintenance certificate for this IP can be pinned for a credential-free
// connection. The caller must confirm maintenance mode on that connection.
func MaintenanceTLS(ctx context.Context, conn net.Conn, auth *tls.Config) (*tls.Config, error) {
	defer conn.Close()
	cfg := auth.Clone()
	cfg.NextProtos = []string{"h2"}
	err := tls.Client(conn, cfg).HandshakeContext(ctx)
	if err == nil {
		return nil, nil
	}
	var invalid *tls.CertificateVerificationError
	var unknown x509.UnknownAuthorityError
	if !errors.As(err, &invalid) || !errors.As(err, &unknown) || len(invalid.UnverifiedCertificates) == 0 {
		return nil, err
	}
	leaf := invalid.UnverifiedCertificates[0]
	if leaf.Subject.CommonName != constants.MaintenanceServiceCommonName || leaf.IsCA || leaf.VerifyHostname(auth.ServerName) != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	return &tls.Config{ServerName: auth.ServerName, RootCAs: roots}, nil
}
