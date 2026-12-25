package rbac

import (
	"context"
	"errors"

	v1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/resources"
)

type environment struct {
	api       dynamic.Interface
	namespace string
}

// The writer uses the current context's namespace. The guard uses the
// reviewed namespace and its own read-only kubeconfig.
func connect(ctx context.Context, namespace string) (environment, error) {
	api, err := resources.ClientFromContext(ctx)
	if err != nil {
		return environment{}, errors.New("cannot open Resources client")
	}
	if namespace == "" {
		env, _ := base.EnvironmentFrom[resources.Environment](ctx)
		config, err := clientcmd.NewClientConfigFromBytes(env.Kubeconfig)
		if err != nil {
			return environment{}, errors.New("invalid Resources kubeconfig")
		}
		namespace, _, err = config.Namespace()
		if err != nil {
			return environment{}, errors.New("missing target namespace")
		}
	}
	if len(validation.IsDNS1123Label(namespace)) != 0 {
		return environment{}, errors.New("invalid target namespace")
	}
	return environment{api, namespace}, nil
}

// The local kubeconfig alias is not an authenticated identity.
func (e environment) identity(ctx context.Context) (Identity, error) {
	resource := schema.GroupVersionResource{Group: "authentication.k8s.io", Version: "v1", Resource: "selfsubjectreviews"}
	review, err := e.api.Resource(resource).Create(ctx, &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "authentication.k8s.io/v1", "kind": "SelfSubjectReview",
	}}, metav1.CreateOptions{})
	if err != nil {
		return Identity{}, errors.New("cannot establish RBAC identity")
	}
	name, _, _ := unstructured.NestedString(review.Object, "status", "userInfo", "username")
	uid, _, _ := unstructured.NestedString(review.Object, "status", "userInfo", "uid")
	if name == "" || name == "system:anonymous" || uid == "" {
		return Identity{}, errors.New("missing RBAC identity")
	}
	return Identity{name, uid}, nil
}

func (e environment) objects(resource string) dynamic.ResourceInterface {
	return e.api.Resource(v1.SchemeGroupVersion.WithResource(resource)).Namespace(e.namespace)
}
