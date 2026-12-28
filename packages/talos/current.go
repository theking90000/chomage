package talos

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/etcd"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/resources"
)

var (
	configurations = schema.GroupVersionResource{Group: "talos.chomage.dev", Version: "v1", Resource: "talosconfigurations"}
	clusters       = schema.GroupVersionResource{Group: "chomage.dev", Version: "v1", Resource: "clusters"}
)

// ConfigurationSpec identifies the machine's role and shared declarations.
type ConfigurationSpec struct {
	Cluster    string `json:"cluster"`
	Type       string `json:"type"`
	Etcd       string `json:"etcd,omitempty"`
	Kubernetes string `json:"kubernetes,omitempty"`
}

type clusterSpec struct {
	ID          string `json:"id"`
	Secret      string `json:"secret"`
	TrustdToken string `json:"trustdToken"`
	TalosCA     string `json:"talosCA"`
}

type selection struct {
	ConfigurationSpec
	identity  clusterSpec
	revisions []resources.Revision
}

// LookupConfiguration reads only the TalosConfiguration. A caller classifying
// peers needs neither their Cluster credentials nor access to the hosts.
func LookupConfiguration(ctx context.Context, name string) (ConfigurationSpec, error) {
	s, err := selectConfiguration(ctx, name)
	if err != nil {
		return ConfigurationSpec{}, err
	}
	return s.ConfigurationSpec, nil
}

func selectConfiguration(ctx context.Context, name string) (*selection, error) {
	var s selection
	rev, err := resources.ReadSpec(ctx, configurations, "TalosConfiguration", name, &s.ConfigurationSpec)
	if err != nil {
		return nil, err
	}
	if s.Type != "controlplane" && s.Type != "worker" {
		return nil, fmt.Errorf("invalid machine type in TalosConfiguration %s", name)
	}
	if len(validation.IsDNS1123Subdomain(s.Cluster)) != 0 ||
		s.Etcd != "" && len(validation.IsDNS1123Subdomain(s.Etcd)) != 0 ||
		s.Kubernetes != "" && len(validation.IsDNS1123Subdomain(s.Kubernetes)) != 0 {
		return nil, fmt.Errorf("invalid configuration reference in TalosConfiguration %s", name)
	}
	if s.Type == "worker" && s.Etcd != "" {
		return nil, fmt.Errorf("worker TalosConfiguration %s cannot select etcd", name)
	}
	if s.Type == "controlplane" && s.Kubernetes != "" && s.Etcd == "" {
		return nil, fmt.Errorf("Kubernetes control plane TalosConfiguration %s requires etcd", name)
	}
	s.revisions = append(s.revisions, rev)
	return &s, nil
}

func selectCluster(ctx context.Context, name string) (*selection, error) {
	s, err := selectConfiguration(ctx, name)
	if err != nil {
		return nil, err
	}
	rev, err := resources.ReadSpec(ctx, clusters, "Cluster", s.Cluster, &s.identity)
	if err != nil {
		return nil, err
	}
	if s.identity.ID == "" {
		return nil, fmt.Errorf("missing ID in Cluster %s", s.Cluster)
	}
	s.revisions = append(s.revisions, rev)
	return s, nil
}

// Current renders the named TalosConfiguration using the caller's Resources
// access and age identities. The caller must clear the returned YAML after use.
func Current(ctx context.Context, name string) ([]byte, error) {
	s, err := selectCluster(ctx, name)
	if err != nil {
		return nil, err
	}
	var inputs renderInputs
	inputs.secret.name = s.identity.Secret
	inputs.token.name = s.identity.TrustdToken
	inputs.ca.name = s.identity.TalosCA
	values := []*credential{&inputs.secret, &inputs.token, &inputs.ca}
	if s.Etcd != "" {
		spec, rev, err := etcd.Current(ctx, s.Etcd)
		if err != nil {
			return nil, err
		}
		s.revisions = append(s.revisions, rev)
		inputs.etcdCA.name = spec.CA
		values = append(values, &inputs.etcdCA)
	}
	if s.Kubernetes != "" {
		spec, rev, err := kubernetes.Current(ctx, s.Kubernetes)
		if err != nil {
			return nil, err
		}
		s.revisions = append(s.revisions, rev)
		inputs.kubernetes = spec
		inputs.bundle.name = spec.Credentials
		values = append(values, &inputs.bundle)
	}
	for _, v := range values {
		v.data, err = v.resolve(ctx)
		if err != nil {
			return nil, err
		}
		defer clear(v.data)
	}

	data, err := inputs.render(s.Type, s.Cluster, s.identity.ID)
	if err != nil {
		return nil, fmt.Errorf("render TalosConfiguration %s: %w", name, err)
	}
	if err := s.recheck(ctx, values...); err != nil {
		clear(data)
		return nil, err
	}
	return data, nil
}

type credential struct {
	name string
	data []byte
}

func (v credential) resolve(ctx context.Context) ([]byte, error) {
	if len(validation.IsDNS1123Subdomain(v.name)) != 0 {
		return nil, errors.New("invalid Credential reference in Cluster")
	}
	data, err := credentials.Resolve(ctx, credentials.Ref{Name: v.name})
	if err != nil {
		return nil, fmt.Errorf("resolve Credential %s: %w", v.name, err)
	}
	return data, nil
}

// A Credential can rotate without any declaration changing.
func (s *selection) recheck(ctx context.Context, values ...*credential) error {
	for _, v := range values {
		fresh, err := v.resolve(ctx)
		if err != nil {
			return err
		}
		same := bytes.Equal(v.data, fresh)
		clear(fresh)
		if !same {
			return fmt.Errorf("Credential %s changed during rendering", v.name)
		}
	}
	for _, rev := range s.revisions {
		if err := rev.Recheck(ctx); err != nil {
			return err
		}
	}
	return ctx.Err()
}
