// Package resources reconciles the local, ephemeral CRD API server.
package resources

import (
	"bytes"
	"context"
	"errors"
	"time"

	client "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/typed/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
)

// Environment gives one child access to the local Resources API.
type Environment struct {
	Kubeconfig []byte `json:"kubeconfig"`
}

// Reconciler owns one server across passes. Call Destroy when finished.
type Reconciler struct {
	config []byte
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
	child, ok := base.EnvironmentFrom[base.Reconciler](ctx)
	if !ok {
		return base.Result{}, errors.New("resources requires one child reconciler")
	}

	state := base.Converged
	if r.config == nil {
		lifetime, stop := context.WithCancel(context.Background())
		config, err := start(lifetime)
		if err != nil {
			stop()
			return base.Result{}, err
		}
		r.config, r.stop = config, stop
		state = base.Pending
	}
	if err := ready(ctx, r.config); err != nil {
		return base.Result{}, err
	}

	env := Environment{Kubeconfig: bytes.Clone(r.config)}
	result, err := child.Reconcile(base.WithEnvironment(ctx, env))
	if err != nil {
		return base.Result{}, err
	}
	return compose.Merge(base.Result{State: state}, result), nil
}

func ready(ctx context.Context, data []byte) error {
	cfg, err := clientcmd.RESTConfigFromKubeConfig(data)
	if err != nil {
		return err
	}
	api, err := client.NewForConfig(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err = wait.PollUntilContextCancel(ctx, 100*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		return api.RESTClient().Get().AbsPath("/readyz").Do(ctx).Error() == nil, nil
	})
	if err != nil {
		return err
	}
	_, err = api.CustomResourceDefinitions().List(ctx, metav1.ListOptions{Limit: 1})
	return err
}
