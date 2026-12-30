package talos

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	talosx509 "github.com/siderolabs/crypto/x509"
	machineapi "github.com/siderolabs/talos/pkg/machinery/api/machine"
	"github.com/siderolabs/talos/pkg/machinery/compatibility"
	machinery "github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/config/generate"
	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"github.com/siderolabs/talos/pkg/machinery/config/machine"
	"github.com/siderolabs/talos/pkg/machinery/config/types/etcd"
	"github.com/siderolabs/talos/pkg/machinery/config/types/k8s"
	"github.com/siderolabs/talos/pkg/machinery/config/types/v1alpha1"
	"github.com/siderolabs/talos/pkg/machinery/constants"
	"go.yaml.in/yaml/v4"
)

// The machine-specific configuration must bind this name to the control planes.
const privateAPI = "https://api.chomage.invalid:6443"

// Only the Kubernetes portion of a Talos secrets bundle belongs to this Credential.
type kubernetesBundle struct {
	Certs struct {
		K8s, K8sAggregator talosx509.PEMEncodedCertificateAndKey
		K8sServiceAccount  talosx509.PEMEncodedKey
	}
	Secrets struct {
		BootstrapToken, SecretboxEncryptionSecret string
	}
}

func (b *kubernetesBundle) clear() {
	clear(b.Certs.K8s.Key)
	clear(b.Certs.K8sAggregator.Key)
	clear(b.Certs.K8sServiceAccount.Key)
}

func (b *kubernetesBundle) load(data []byte) bool {
	if yaml.Load(data, b, yaml.WithKnownFields()) != nil {
		return false
	}
	if !checkAuthority(&b.Certs.K8s) || !checkAuthority(&b.Certs.K8sAggregator) ||
		!tokenPattern.MatchString(b.Secrets.BootstrapToken) {
		return false
	}
	key, err := base64.StdEncoding.Strict().DecodeString(b.Secrets.SecretboxEncryptionSecret)
	defer clear(key)
	if err != nil || len(key) != 32 || base64.StdEncoding.EncodeToString(key) != b.Secrets.SecretboxEncryptionSecret {
		return false
	}
	_, err = b.Certs.K8sServiceAccount.GetKey()
	return err == nil
}

// components uses the pinned Talos generator for role-specific documents. Always
// supply a bundle so the generator never creates or replaces a credential.
func (in renderInputs) components(root *v1alpha1.Config, authority *talosx509.PEMEncodedCertificateAndKey, name, id, secret string) ([]config.Document, error) {
	contract := machinery.TalosVersion1_15
	bundle := &secrets.Bundle{
		Cluster:    &secrets.Cluster{ID: id, Secret: secret},
		TrustdInfo: &secrets.TrustdInfo{Token: root.MachineConfig.MachineToken},
		Certs:      &secrets.Certs{OS: authority},
		Secrets:    &secrets.Secrets{},
	}
	if in.etcdCA.name == "" {
		contract = contract.DisableEtcd()
	} else {
		ca, err := in.etcdCA.authority()
		if err != nil {
			return nil, err
		}
		defer clear(ca.Key)
		bundle.Certs.Etcd = ca
	}

	release := constants.DefaultKubernetesVersion
	if in.bundle.name == "" {
		contract = contract.DisableKubernetes()
	} else {
		release = in.kubernetes.Version
		target, err := compatibility.ParseTalosVersion(&machineapi.VersionInfo{Tag: contract.String()})
		if err != nil {
			return nil, errors.New("invalid Talos version contract")
		}
		v, err := compatibility.ParseKubernetesVersion(release)
		if err != nil || v.SupportedWith(target) != nil {
			return nil, fmt.Errorf("Kubernetes %s is unsupported by Talos %s", release, contract)
		}
		var k kubernetesBundle
		defer k.clear()
		if !k.load(in.bundle.data) {
			return nil, fmt.Errorf("invalid Kubernetes bundle in Credential %s", in.bundle.name)
		}
		bundle.Certs.K8s = &k.Certs.K8s
		bundle.Certs.K8sAggregator = &k.Certs.K8sAggregator
		bundle.Certs.K8sServiceAccount = &k.Certs.K8sServiceAccount
		bundle.Secrets.BootstrapToken = k.Secrets.BootstrapToken
		bundle.Secrets.SecretboxEncryptionSecret = k.Secrets.SecretboxEncryptionSecret
		root.ClusterConfig.BootstrapToken = k.Secrets.BootstrapToken
	}

	// Each service trusts its own authority. checkAuthority normalized these
	// certificates before the comparison, including the public worker CA.
	certs := bundle.Certs
	authorities := []*talosx509.PEMEncodedCertificateAndKey{certs.OS, certs.Etcd, certs.K8s, certs.K8sAggregator}
	for i, ca := range authorities {
		for _, other := range authorities[:i] {
			if ca != nil && other != nil && bytes.Equal(ca.Crt, other.Crt) {
				return nil, errors.New("Talos, etcd, Kubernetes and aggregation require separate CAs")
			}
		}
	}

	input, err := generate.NewInput(name, privateAPI, release, generate.WithVersionContract(contract),
		generate.WithSecretsBundle(bundle), generate.WithAllowSchedulingOnControlPlanes(in.kubernetes.AllowSchedulingOnControlPlanes))
	if err != nil {
		return nil, errors.New("cannot prepare Talos component configuration")
	}
	if in.bundle.name != "" {
		input.PodNet, input.ServiceNet = in.kubernetes.PodSubnets, in.kubernetes.ServiceSubnets
	}
	role, err := machine.ParseType(root.MachineConfig.MachineType)
	if err != nil {
		return nil, errors.New("invalid Talos role")
	}
	generated, err := input.Config(role)
	if err != nil {
		return nil, errors.New("cannot generate Talos component configuration")
	}
	// Keep the existing identity and discovery documents. Host, network and
	// install settings belong to Enrollment, never to the SDK defaults.
	var docs []config.Document
	for _, doc := range generated.Documents() {
		if kubelet, ok := doc.(*k8s.KubeletConfigV1Alpha1); ok {
			if kubelet.KubeletConfig.Object == nil {
				kubelet.KubeletConfig.Object = map[string]any{}
			}
			kubelet.KubeletConfig.Object["serverTLSBootstrap"] = true
		}
		if doc.Kind() == etcd.EtcdCAConfig || doc.Kind() == etcd.EtcdMemberConfig || strings.HasPrefix(doc.Kind(), "Kube") {
			docs = append(docs, doc)
		}
	}
	if in.bundle.name != "" && role == machine.TypeControlPlane {
		access := k8s.NewKubeTalosAPIAccessConfigV1Alpha1()
		access.AccessAllowedRoles = []string{"os:admin"}
		access.AccessAllowedKubernetesNamespaces = []string{"chomage-system"}
		docs = append(docs, access)
	}
	return docs, nil
}
