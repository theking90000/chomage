package talos

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/resources"
)

var (
	configurations = schema.GroupVersionResource{Group: "talos.chomage.dev", Version: "v1", Resource: "talosconfigurations"}
	clusters       = schema.GroupVersionResource{Group: "chomage.dev", Version: "v1", Resource: "clusters"}
)

type selection struct {
	api             dynamic.Interface
	config, cluster declaration
	role            string
	identity        map[string]string
}

// ConfigurationSpec identifies the declared cluster and role of a machine.
type ConfigurationSpec struct {
	Cluster string
	Type    string
}

// LookupConfiguration reads only the TalosConfiguration. A caller classifying
// peers needs neither their Cluster credentials nor access to the hosts.
func LookupConfiguration(ctx context.Context, name string) (ConfigurationSpec, error) {
	s, err := selectConfiguration(ctx, name)
	if err != nil {
		return ConfigurationSpec{}, err
	}
	return ConfigurationSpec{Cluster: s.cluster.name, Type: s.role}, nil
}

func selectConfiguration(ctx context.Context, name string) (*selection, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return nil, errors.New("cannot open Resources client for TalosConfiguration lookup")
	}
	config := declaration{resource: configurations, kind: "TalosConfiguration", name: name}
	spec, err := config.read(ctx, api)
	if err != nil {
		return nil, err
	}
	role := spec["type"]
	if role != "controlplane" && role != "worker" {
		return nil, fmt.Errorf("invalid machine type in TalosConfiguration %s", name)
	}
	cluster := declaration{resource: clusters, kind: "Cluster", name: spec["cluster"]}
	if len(validation.IsDNS1123Subdomain(cluster.name)) != 0 {
		return nil, fmt.Errorf("invalid Cluster name in TalosConfiguration %s", name)
	}
	return &selection{api: api, config: config, cluster: cluster, role: role}, nil
}

func selectCluster(ctx context.Context, name string) (*selection, error) {
	s, err := selectConfiguration(ctx, name)
	if err != nil {
		return nil, err
	}
	s.identity, err = s.cluster.read(ctx, s.api)
	if err != nil {
		return nil, err
	}
	if s.identity["id"] == "" {
		return nil, fmt.Errorf("missing ID in Cluster %s", s.cluster.name)
	}
	return s, nil
}

// Current renders the named TalosConfiguration using the caller's Resources
// access and age identities. The caller must clear the returned YAML after use.
func Current(ctx context.Context, name string) ([]byte, error) {
	s, err := selectCluster(ctx, name)
	if err != nil {
		return nil, err
	}
	secret := credential{name: s.identity["secret"]}
	token := credential{name: s.identity["trustdToken"]}
	ca := credential{name: s.identity["talosCA"]}
	values := []*credential{&secret, &token, &ca}
	for _, v := range values {
		v.data, err = v.resolve(ctx)
		if err != nil {
			return nil, err
		}
		defer clear(v.data)
	}

	data, err := render(s.role, s.identity["id"], secret, token, ca)
	if err != nil {
		return nil, fmt.Errorf("render TalosConfiguration %s: %w", name, err)
	}
	if err := s.recheck(ctx, values...); err != nil {
		clear(data)
		return nil, err
	}
	return data, nil
}

type declaration struct {
	resource   schema.GroupVersionResource
	kind, name string
	uid        types.UID
	version    string
}

func (d *declaration) read(ctx context.Context, api dynamic.Interface) (map[string]string, error) {
	if len(validation.IsDNS1123Subdomain(d.name)) != 0 {
		return nil, fmt.Errorf("invalid %s name", d.kind)
	}
	obj, err := api.Resource(d.resource).Get(ctx, d.name, metav1.GetOptions{})
	if err != nil {
		// Avoid echoing an API error body containing submitted values.
		cause := errors.New("read failed")
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case apierrors.IsNotFound(err):
			cause = fs.ErrNotExist
		case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
			cause = fs.ErrPermission
		}
		return nil, fmt.Errorf("get %s %s: %w", d.kind, d.name, cause)
	}
	spec, ok, err := unstructured.NestedStringMap(obj.Object, "spec")
	if err != nil || !ok || obj.GetKind() != d.kind || obj.GetAPIVersion() != d.resource.GroupVersion().String() ||
		obj.GetName() != d.name || obj.GetNamespace() != "" || obj.GetDeletionTimestamp() != nil ||
		obj.GetUID() == "" || obj.GetResourceVersion() == "" {
		return nil, fmt.Errorf("invalid or terminating %s %s", d.kind, d.name)
	}
	if d.uid != "" && (d.uid != obj.GetUID() || d.version != obj.GetResourceVersion()) {
		return nil, fmt.Errorf("%s %s changed during rendering", d.kind, d.name)
	}
	d.uid, d.version = obj.GetUID(), obj.GetResourceVersion()
	return spec, nil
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

// A Credential can rotate without either declaration changing.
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
	for _, d := range []*declaration{&s.cluster, &s.config} {
		if _, err := d.read(ctx, s.api); err != nil {
			return err
		}
	}
	return ctx.Err()
}
