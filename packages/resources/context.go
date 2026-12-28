// Package resources provides access to the shared resource API.
package resources

import (
	"bytes"
	"context"
	"errors"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
)

type kubeconfigKey struct{}

// WithKubeconfig supplies API access for this context and its descendants.
func WithKubeconfig(ctx context.Context, config []byte) context.Context {
	return context.WithValue(ctx, kubeconfigKey{}, bytes.Clone(config))
}

// KubeconfigFromContext returns a copy of the explicitly supplied kubeconfig.
func KubeconfigFromContext(ctx context.Context) ([]byte, error) {
	config, _ := ctx.Value(kubeconfigKey{}).([]byte)
	if len(config) == 0 {
		return nil, errors.New("missing Resources kubeconfig")
	}
	return bytes.Clone(config), nil
}

// ClientFromContext builds a client for the supplied Resources API.
func ClientFromContext(ctx context.Context) (dynamic.Interface, error) {
	config, err := KubeconfigFromContext(ctx)
	if err != nil {
		return nil, err
	}
	cfg, err := clientcmd.RESTConfigFromKubeConfig(config)
	if err != nil {
		return nil, err
	}
	return dynamic.NewForConfig(cfg)
}
