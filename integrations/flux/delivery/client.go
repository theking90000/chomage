package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

type client struct {
	projectOpaque    func(string, coreapi.KeyDelivery, func([]byte) error) error
	approve          func(context.Context, string) error
	charts           map[string]map[string]string // verified OCI annotations for this immutable session
	upstream         map[string][][]byte          // requested files from the same verified Helm layer
	reportComponents func([]ComponentStatus)
	registryAuth     map[string][]byte
	operatorIdentity []byte
	clusterWriter    []byte
	access           observe.Access
	config           instance.Config
	credentials      credentials
	bound            deliveryScope
	verifySource     func(context.Context) error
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
		"ClusterRole":              "clusterroles", "ClusterRoleBinding": "clusterrolebindings",
		"ValidatingAdmissionPolicy": "validatingadmissionpolicies", "ValidatingAdmissionPolicyBinding": "validatingadmissionpolicybindings",
		"Registry": "registries", "Cluster": "clusters", "Application": "applications", "KubernetesAccess": "kubernetesaccesses",
		"Pod": "pods", "Deployment": "deployments", "Namespace": "namespaces", "ServiceAccount": "serviceaccounts", "Secret": "secrets", "ConfigMap": "configmaps", "Role": "roles", "RoleBinding": "rolebindings",
		"GitRepository": "gitrepositories", "Kustomization": "kustomizations", "HelmRepository": "helmrepositories", "OCIRepository": "ocirepositories", "HelmRelease": "helmreleases",
	}[o.Kind]
}

func (k client) call(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// A checkout check can finish at the deadline before the cancellation
	// timer runs. Never dispatch on the strength of a pending timer.
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return nil, context.DeadlineExceeded
	}
	if k.request != nil {
		return k.request(ctx, method, path, body)
	}
	if err := k.access.Recheck(k.config); err != nil {
		return nil, observe.ErrProfile
	}
	limit := int64(4 << 20)
	data, err := k.access.Kubernetes(ctx, method, path, body, limit)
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
	// Group only known non-secret collections, scoped to one API and
	// namespace. Never filter by ownership: foreign names must still conflict.
	var groups [][]int
	byPath := make(map[string]int)
	for i, o := range objects {
		switch o.Kind {
		case "Namespace", "ServiceAccount", "Role", "RoleBinding", "Application", "KubernetesAccess":
			path := collection(o)
			if n, ok := byPath[path]; ok {
				groups[n] = append(groups[n], i)
				continue
			}
			byPath[path] = len(groups)
		}
		groups = append(groups, []int{i})
	}

	live := make([]kubernetes.Fields, len(objects))
	err := kubernetes.Parallel(ctx, len(groups), func(n int) error {
		group := groups[n]
		first := objects[group[0]]
		if len(group) == 1 {
			var err error
			live[group[0]], err = k.get(ctx, first)
			return err
		}
		items, err := k.list(ctx, first.APIVersion, first.Kind, collection(first))
		if err != nil {
			return fmt.Errorf("list %s, %w", first.Kind, err)
		}
		wanted := make(map[string]int, len(group))
		for _, i := range group {
			wanted[objects[i].Metadata.Name] = i
		}
		for _, item := range items {
			name := field(item, "metadata", "name")
			if name == "" || field(item, "metadata", "namespace") != first.Metadata.Namespace {
				return fmt.Errorf("invalid %s list identity", first.Kind)
			}
			i, ok := wanted[name]
			if !ok {
				continue
			}
			// Typed Kubernetes lists can omit type metadata on each item.
			if _, ok := item["kind"]; !ok {
				item["kind"] = first.Kind
			}
			if _, ok := item["apiVersion"]; !ok {
				item["apiVersion"] = first.APIVersion
			}
			if live[i] != nil || !sameObject(objects[i], item) {
				return fmt.Errorf("unexpected or duplicate %s %s in list", first.Kind, name)
			}
			live[i] = item
		}
		return nil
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
		coreapi.UUID(field(m, "uid")) && field(m, "resourceVersion") != ""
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
