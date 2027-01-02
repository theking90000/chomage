package kubernetes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"reflect"
	"syscall"
	"time"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/kubernetes/transport"
	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment"
)

type Client = transport.Client

type kubeconfigKey struct{}

// WithKubeconfig explicitly selects the target API independently of Resources.
func WithKubeconfig(ctx context.Context, config []byte) context.Context {
	return context.WithValue(ctx, kubeconfigKey{}, bytes.Clone(config))
}

// ClientFromContext uses the supplied kubeconfig or, when none was supplied,
// the cluster and WireGuard route declared in Resources.
func ClientFromContext(ctx context.Context) (*Client, error) {
	if config, ok := ctx.Value(kubeconfigKey{}).([]byte); ok {
		cfg, err := clientcmd.RESTConfigFromKubeConfig(config)
		if err != nil {
			return nil, err
		}
		api, err := dynamic.NewForConfig(cfg)
		if err != nil {
			return nil, err
		}
		return &Client{Interface: api}, nil
	}
	route, err := talosenrollment.KubernetesEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	auth, err := talos.KubernetesClientTLS(ctx, route.Configuration, 10*time.Minute)
	if err != nil {
		return nil, fmt.Errorf("issue Kubernetes admin certificate for Cluster/%s: %w", route.Cluster, err)
	}
	device, err := network.ClientFromContext(ctx, route.AccessFrom)
	if err != nil {
		return nil, fmt.Errorf("open Kubernetes route to Cluster/%s: %w", route.Cluster, err)
	}
	fresh, err := talosenrollment.KubernetesEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	if device.Revision() != route.Source.Revision || !reflect.DeepEqual(route, fresh) {
		return nil, errors.New("Kubernetes route changed during client setup")
	}
	return transport.Open(ctx, device, route.Addresses, auth)
}

// Reconciler scopes one pass to the declared Kubernetes target. Without a
// target there are no objects in scope. Unavailable client prerequisites block this pass.
type Reconciler func(context.Context, dynamic.Interface) (base.Result, error)

func (r Reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	slog.DebugContext(ctx, "Kubernetes client setup started")
	start := time.Now()
	client, err := ClientFromContext(ctx)
	slog.DebugContext(ctx, "Kubernetes client setup finished", "duration", time.Since(start), "failed", err != nil && !errors.Is(err, talosenrollment.ErrNoKubernetes))
	if errors.Is(err, talosenrollment.ErrNoKubernetes) {
		return base.Result{State: base.Converged}, nil
	}
	if err != nil {
		if ctx.Err() != nil {
			return base.Result{}, ctx.Err()
		}
		// A sibling may still be publishing the declarations needed for access.
		return base.Result{State: base.Blocked, Message: err.Error()}, nil
	}
	defer client.Close()
	result, err := r(ctx, client)
	if ctx.Err() != nil {
		return base.Result{}, ctx.Err()
	}
	// A declared API may still be starting. Keep sibling results visible
	// while the runner waits for a fresh observation.
	// WireGuard reports TCP connect failures without a syscall errno.
	var op *net.OpError
	var request *url.Error
	if errors.As(err, &request) && (errors.Is(request, context.DeadlineExceeded) ||
		errors.Is(request, syscall.ETIMEDOUT) || errors.Is(request, syscall.ECONNREFUSED) ||
		errors.Is(request, syscall.EHOSTUNREACH) || errors.Is(request, syscall.ENETUNREACH) ||
		(errors.As(request, &op) && op.Op == "connect" && op.Net == "tcp")) {
		return base.Result{State: base.Unknown, Message: "Kubernetes API unavailable: " + request.Err.Error()}, nil
	}
	return result, err
}
