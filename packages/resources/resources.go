// Package resources reconciles the local, ephemeral CRD API server.
package resources

import (
	"bytes"
	"context"
	"errors"
	"os"
	"time"

	client "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/typed/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/theking90000/chomage/base"
)

// Reconciler owns one server for the lifetime of the native process.
type Reconciler struct {
	Kubeconfig string
	config     []byte
}

func (r *Reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	if r.Kubeconfig == "" {
		return base.Result{State: base.Blocked, Message: "Provide -kubeconfig in a private session directory"}, nil
	}
	state := base.Converged
	info, err := os.Lstat(r.Kubeconfig)
	if errors.Is(err, os.ErrNotExist) {
		if r.config == nil {
			r.config, err = start(context.Background())
			if err != nil {
				return base.Result{}, err
			}
		}
		file, err := os.OpenFile(r.Kubeconfig, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return base.Result{}, err
		}
		_, err = file.Write(r.config)
		if err := errors.Join(err, file.Close()); err != nil {
			return base.Result{}, err
		}
		state = base.Pending
	} else if err != nil {
		return base.Result{}, err
	} else if r.config == nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return base.Result{State: base.Blocked, Message: "Use a fresh private kubeconfig path"}, nil
	}

	data, err := os.ReadFile(r.Kubeconfig)
	if err != nil {
		return base.Result{}, err
	}
	if !bytes.Equal(data, r.config) {
		return base.Result{State: base.Blocked, Message: "Session kubeconfig has changed"}, nil
	}
	cfg, err := clientcmd.RESTConfigFromKubeConfig(data)
	if err != nil {
		return base.Result{}, err
	}
	api, err := client.NewForConfig(cfg)
	if err != nil {
		return base.Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err = wait.PollUntilContextCancel(ctx, 100*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		return api.RESTClient().Get().AbsPath("/readyz").Do(ctx).Error() == nil, nil
	})
	if err != nil {
		return base.Result{}, err
	}
	if _, err := api.CustomResourceDefinitions().List(ctx, metav1.ListOptions{Limit: 1}); err != nil {
		return base.Result{}, err
	}
	return base.Result{State: state, Message: "Local CRD API is serving"}, nil
}
