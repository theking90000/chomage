// Package incluster supplies the Pod's API as both inventory and managed cluster.
package incluster

import (
	"context"
	"errors"

	"github.com/siderolabs/talos/pkg/machinery/constants"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/talos"
)

type reconciler struct{ child base.Reconciler }

// New runs child with the Pod's ServiceAccount on each pass.
func New(child base.Reconciler) base.Reconciler { return reconciler{child} }

func (r reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return base.Result{}, err
	}
	return r.run(ctx, cfg)
}

func (r reconciler) run(ctx context.Context, cfg *rest.Config) (base.Result, error) {
	if cfg.CAFile == "" || cfg.BearerTokenFile == "" {
		return base.Result{}, errors.New("missing ServiceAccount CA or token file")
	}
	// Reference the projection so even cached clients follow token rotation.
	config, err := clientcmd.Write(api.Config{
		Clusters:       map[string]*api.Cluster{"pod": {Server: cfg.Host, CertificateAuthority: cfg.CAFile}},
		AuthInfos:      map[string]*api.AuthInfo{"pod": {TokenFile: cfg.BearerTokenFile}},
		Contexts:       map[string]*api.Context{"pod": {Cluster: "pod", AuthInfo: "pod"}},
		CurrentContext: "pod",
	})
	if err != nil {
		return base.Result{}, err
	}
	ctx = talos.WithTalosconfigFile(ctx, constants.ServiceAccountMountPath+"/"+constants.TalosconfigFilename)
	ctx = resources.WithKubeconfig(ctx, config)
	return r.child.Reconcile(kubernetes.WithKubeconfig(ctx, config))
}
