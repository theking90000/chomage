// Package resources provides access to the shared resource API.
package resources

import (
	"context"
	"errors"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/theking90000/chomage/base"
)

// Environment gives one child access to the local Resources API.
type Environment struct {
	Kubeconfig []byte `json:"kubeconfig"`
}

// Client returns a dynamic Kubernetes client for env.
func Client(env Environment) (dynamic.Interface, error) {
	cfg, err := clientcmd.RESTConfigFromKubeConfig(env.Kubeconfig)
	if err != nil {
		return nil, err
	}
	return dynamic.NewForConfig(cfg)
}

// ClientFromContext returns a dynamic client for the Resources environment in ctx.
func ClientFromContext(ctx context.Context) (dynamic.Interface, error) {
	env, ok := base.EnvironmentFrom[Environment](ctx)
	if !ok {
		return nil, errors.New("missing resources environment")
	}
	return Client(env)
}
