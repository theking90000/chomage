package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

type client struct {
	registryAuth     []byte
	operatorIdentity []byte
	clusterWriter    []byte
	access           observe.Access
	config           intent.Config
	approval         approval
	uids             map[string]string
	revision         string
	verifyRevision   func(context.Context) error
	request          func(context.Context, string, string, []byte) ([]byte, error)
}

var errRequest = errors.New("Kubernetes request failed")

// The binding only uses these fixed, versioned APIs. No discovery, implicit
// current namespace, or local kubeconfig is involved.
func collection(o kubernetes.Object) string {
	prefix := "/apis/" + o.APIVersion
	if o.APIVersion == "v1" {
		prefix = "/api/v1"
	}
	if o.Metadata.Namespace != "" {
		prefix += "/namespaces/" + o.Metadata.Namespace
	}
	return prefix + "/" + map[string]string{
		"CustomResourceDefinition": "customresourcedefinitions",
		"Namespace":                "namespaces", "ServiceAccount": "serviceaccounts", "Secret": "secrets", "Role": "roles", "RoleBinding": "rolebindings",
		"GitRepository": "gitrepositories", "Kustomization": "kustomizations", "HelmRepository": "helmrepositories", "OCIRepository": "ocirepositories", "HelmRelease": "helmreleases",
	}[o.Kind]
}

func (k client) call(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if k.request != nil {
		return k.request(ctx, method, path, body)
	}
	if err := k.access.Recheck(k.config); err != nil {
		return nil, observe.ErrProfile
	}
	data, err := k.access.Kubernetes(ctx, method, path, body, 4<<20)
	// Only an ambiguous create can justify re-observing and retrying.
	// A 429 is an explicit rejection. Reads have their own bounded backoff.
	if method == "POST" && err != nil && !errors.Is(err, observe.ErrProfile) {
		var status apierrors.APIStatus
		if !errors.As(err, &status) || status.Status().Code >= 500 {
			return nil, fmt.Errorf("%w, %w", errRequest, err)
		}
	}
	return data, err
}

func (k client) readAll(ctx context.Context, objects []kubernetes.Object) ([]kubernetes.Fields, error) {
	live := make([]kubernetes.Fields, len(objects))
	err := kubernetes.Parallel(ctx, len(objects), func(i int) error {
		var err error
		live[i], err = k.get(ctx, objects[i])
		return err
	})
	return live, err
}

func (k client) get(ctx context.Context, o kubernetes.Object) (map[string]any, error) {
	b, err := k.call(ctx, "GET", collection(o)+"/"+o.Metadata.Name, nil)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	defer clear(b)
	if err != nil {
		return nil, fmt.Errorf("read %s %s, %w", o.Kind, o.Metadata.Name, err)
	}

	var live map[string]any
	if json.Unmarshal(b, &live) != nil || !sameObject(o, live) {
		return nil, errors.New("unexpected response identity from Kubernetes")
	}
	return live, nil
}
func sameObject(o kubernetes.Object, live kubernetes.Fields) bool {
	m := child(live, "metadata")
	return live["apiVersion"] == o.APIVersion && live["kind"] == o.Kind && m["name"] == o.Metadata.Name &&
		field(m, "namespace") == o.Metadata.Namespace && m["deletionTimestamp"] == nil &&
		intent.UUID(field(m, "uid")) && field(m, "resourceVersion") != ""
}
func child(m map[string]any, k string) map[string]any {
	v, _ := m[k].(map[string]any)
	return v
}
func field(m map[string]any, path ...string) string {
	for i, k := range path {
		if i == len(path)-1 {
			v, _ := m[k].(string)
			return v
		}
		m = child(m, k)
	}
	return ""
}
func (k client) checkUID(ctx context.Context) error {
	o := kubernetes.Resource("v1", "Namespace", "", "kube-system", nil)
	live, err := k.get(ctx, o)
	if err != nil {
		return fmt.Errorf("cannot verify cluster identity, %w", err)
	}
	if field(live, "metadata", "uid") != k.config.Cluster.Trust.SystemUID {
		return errors.New("cluster identity changed or unavailable")
	}
	return nil
}
