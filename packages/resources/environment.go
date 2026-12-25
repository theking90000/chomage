// Package resources provides access to the shared resource API.
package resources

import (
	"context"
	"errors"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/theking90000/chomage/base"
)

// Environment gives one child access to the local Resources API.
type Environment struct {
	Kubeconfig []byte `json:"kubeconfig"`
}

// Client returns a Kubernetes client for the current Resources environment.
func Client(ctx context.Context) (*kubernetes.Clientset, error) {
	env, ok := base.EnvironmentFrom[Environment](ctx)
	if !ok {
		return nil, errors.New("missing resources environment")
	}
	cfg, err := clientcmd.RESTConfigFromKubeConfig(env.Kubeconfig)
	if err != nil {
		return nil, err
	}
	return kubernetes.NewForConfig(cfg)
}
