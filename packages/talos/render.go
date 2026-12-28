package talos

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/url"
	"regexp"
	"time"

	talosx509 "github.com/siderolabs/crypto/x509"
	"github.com/siderolabs/talos/pkg/machinery/config/types/cluster"
	"github.com/siderolabs/talos/pkg/machinery/config/types/v1alpha1"
	"github.com/siderolabs/talos/pkg/machinery/constants"
	"go.yaml.in/yaml/v4"
)

var trustdToken = regexp.MustCompile(`^[a-z0-9]{6}\.[a-z0-9]{16}$`)

// Construct the Talos identity and discovery settings. Enrollment supplies the install
// target, network and management address when it builds the final configuration.
func render(role, id string, secret, token, ca credential) ([]byte, error) {
	identity := cluster.NewDiscoveryIdentityConfigV1Alpha1(id, string(bytes.TrimSpace(secret.data)))
	if _, err := identity.Validate(metal{}); err != nil {
		// Native validation errors may include the secret itself.
		return nil, fmt.Errorf("invalid cluster secret in Credential %s", secret.name)
	}
	value := bytes.TrimSpace(token.data)
	if !trustdToken.Match(value) {
		return nil, fmt.Errorf("invalid trustd token in Credential %s", token.name)
	}
	authority, err := ca.authority()
	if err != nil {
		return nil, err
	}
	defer clear(authority.Key)
	machine := &v1alpha1.MachineConfig{
		MachineType:  role,
		MachineToken: string(value),
		MachineCA:    &talosx509.PEMEncodedCertificateAndKey{Crt: authority.Crt},
	}
	if role == "controlplane" {
		machine.MachineCA.Key = authority.Key
	} else {
		// Match Talos 1.15's worker generator when authenticating trustd.
		machine.MachineFeatures = &v1alpha1.FeaturesConfig{TrustdCheckExtKeyUsage: new(true)}
	}
	endpoint, err := url.Parse(constants.DefaultDiscoveryServiceEndpoint)
	if err != nil {
		return nil, fmt.Errorf("parse Talos discovery endpoint: %w", err)
	}
	return encode(&v1alpha1.Config{
		ConfigVersion: "v1alpha1",
		MachineConfig: machine,
		ClusterConfig: &v1alpha1.ClusterConfig{},
	}, identity, cluster.NewDiscoveryServiceConfigV1Alpha1("default", endpoint))
}

func (ca credential) authority() (*talosx509.PEMEncodedCertificateAndKey, error) {
	var authority talosx509.PEMEncodedCertificateAndKey
	if yaml.Load(ca.data, &authority, yaml.WithKnownFields()) == nil {
		pair, err := tls.X509KeyPair(authority.Crt, authority.Key)
		if err == nil && len(pair.Certificate) == 1 && validCA(pair.Leaf) {
			// TLS skips unrelated PEM blocks. Only forward the parsed certificate.
			clear(authority.Crt)
			authority.Crt = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pair.Leaf.Raw})
			return &authority, nil
		}
	}
	clear(authority.Key)
	clear(authority.Crt)
	return nil, fmt.Errorf("invalid Talos CA pair in Credential %s", ca.name)
}

func validCA(cert *x509.Certificate) bool {
	now := time.Now()
	return cert != nil && cert.IsCA && cert.KeyUsage&x509.KeyUsageCertSign != 0 &&
		!now.Before(cert.NotBefore) && now.Before(cert.NotAfter)
}
