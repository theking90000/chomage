// Package server reconciles the local, ephemeral CRD API server.
package server

import (
	"context"
	"errors"
	"log/slog"
	"time"

	client "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/typed/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
)

type childKey struct{}

// WithChild selects the reconciler that receives access to this server.
func WithChild(ctx context.Context, child base.Reconciler) context.Context {
	return context.WithValue(ctx, childKey{}, child)
}

// Reconciler owns one server across passes. Call Destroy when finished.
type Reconciler struct {
	config []byte
	api    *client.ApiextensionsV1Client
	stop   context.CancelFunc
}

func (r *Reconciler) Destroy() {
	if r.stop != nil {
		r.stop()
		*r = Reconciler{}
	}
}

func (r *Reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	child, ok := ctx.Value(childKey{}).(base.Reconciler)
	if !ok {
		return base.Result{}, errors.New("resources requires one child reconciler")
	}

	state := base.Converged
	if r.config == nil {
		lifetime, stop := context.WithCancel(context.Background())
		slog.InfoContext(ctx, "Starting local Resources API")
		config, err := start(lifetime)
		if err != nil {
			stop()
			return base.Result{}, err
		}
		r.config, r.stop = config, stop
		state = base.Pending
	}
	if r.api == nil {
		cfg, err := clientcmd.RESTConfigFromKubeConfig(r.config)
		if err != nil {
			return base.Result{}, err
		}
		r.api, err = client.NewForConfig(cfg)
		if err != nil {
			return base.Result{}, err
		}
	}
	if err := ready(ctx, r.api); err != nil {
		return base.Result{}, err
	}

	// A nested server must select its own child.
	ctx = WithChild(ctx, nil)
	result, err := child.Reconcile(resources.WithKubeconfig(ctx, r.config))
	if err != nil {
		return base.Result{}, err
	}
	return compose.Merge(base.Result{State: state}, result), nil
}

func ready(ctx context.Context, api *client.ApiextensionsV1Client) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err := wait.PollUntilContextCancel(ctx, 100*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		return api.RESTClient().Get().AbsPath("/readyz").Do(ctx).Error() == nil, nil
	})
	if err != nil {
		return err
	}
	_, err = api.CustomResourceDefinitions().List(ctx, metav1.ListOptions{Limit: 1})
	return err
}
