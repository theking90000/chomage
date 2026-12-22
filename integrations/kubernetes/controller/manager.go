// Package controller shares manager setup and reconciliation helpers between Chomage controllers.
package controller

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// RunOnce bounds each attempt and sanitizes errors before controller-runtime
// logs them and backs off. API errors can include submitted values.
func RunOnce(ctx context.Context, req ctrl.Request, fn func(context.Context, client.ObjectKey) error) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return Diagnostic("reconcile", fn(ctx, req.NamespacedName))
}

// Main starts a single controller in the workload namespace passed by its chart.
func Main(owner string, setup func(context.Context, ctrl.Manager) error) {
	ctrl.SetLogger(logr.FromSlogHandler(slog.Default().Handler()))
	if err := run(ctrl.SetupSignalHandler(), owner, setup); err != nil {
		log.Fatal(err)
	}
}

// Watch registers all informers before startup. Controller-runtime creates
// them lazily, so checking only the indexed caches can pass too early.
func Watch(ctx context.Context, mgr ctrl.Manager, kind string, r reconcile.Reconciler, dependencies map[string]handler.EventHandler) error {
	primary := Resource(kind)
	builder := ctrl.NewControllerManagedBy(mgr).For(primary)
	watched := []*unstructured.Unstructured{primary}
	for name, h := range dependencies {
		dep := Resource(name)
		builder.Watches(dep, h)
		watched = append(watched, dep)
	}
	for _, obj := range watched {
		informer, err := mgr.GetCache().GetInformer(ctx, obj)
		if err != nil {
			return err
		}
		if err := mgr.AddReadyzCheck(kind+"-"+obj.GetKind(), func(*http.Request) error {
			if !informer.HasSynced() || informer.IsStopped() {
				return errors.New("watch cache unavailable")
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return builder.Complete(r)
}

func run(ctx context.Context, owner string, setup func(context.Context, ctrl.Manager) error) error {
	if len(os.Args) != 2 || os.Args[1] == "" {
		return errors.New("expected workload namespace")
	}
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return errors.New("in-cluster configuration unavailable")
	}
	period := 10 * time.Minute
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Cache:                  cache.Options{DefaultNamespaces: map[string]cache.Config{os.Args[1]: {}}, SyncPeriod: &period, ReaderFailOnMissingInformer: true},
		Client:                 client.Options{FieldOwner: owner, Cache: &client.CacheOptions{Unstructured: true}},
		Metrics:                server.Options{BindAddress: "127.0.0.1:8080"},
		HealthProbeBindAddress: ":8081",
		LivenessEndpointName:   "/livez",
	})
	if err != nil {
		return err
	}
	if err := mgr.AddHealthzCheck("ping", healthz.Ping); err != nil {
		return err
	}
	if err := setup(ctx, mgr); err != nil {
		return err
	}
	return mgr.Start(ctx)
}
