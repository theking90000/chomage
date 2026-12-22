package profile

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"

	"github.com/siderolabs/talos/pkg/machinery/client"
	"github.com/siderolabs/talos/pkg/machinery/client/config"

	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

// TalosTLS extracts only the session's verified client identity and trust
// root. Each probe must verify its own private destination address.
func (s *Session) TalosTLS(c instance.Config) (*tls.Config, error) {
	if !s.matches(c) {
		return nil, errDesired
	}
	cfg, err := config.FromBytes(s.pair.Talos)
	if err != nil || cfg.Context != c.Cluster.Name || cfg.Contexts[cfg.Context] == nil {
		return nil, errDesired
	}
	current := cfg.Contexts[cfg.Context]
	cert, err := client.CertificateFromConfigContext(current)
	if err != nil || cert == nil {
		return nil, errDesired
	}
	ca, err := base64.StdEncoding.DecodeString(current.CA)
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(ca) {
		return nil, errDesired
	}
	return &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{*cert}}, nil
}
