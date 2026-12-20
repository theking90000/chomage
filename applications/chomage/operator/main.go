package main

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/go-logr/logr"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/theking90000/chomage/configuration/intent"
)

func resource(kind string) *object {
	obj := &object{}
	obj.SetAPIVersion(intent.LocalAPIVersion)
	if kind == "ServiceAccount" {
		obj.SetAPIVersion("v1")
	}
	if kind == "OCIRepository" || kind == "HelmRepository" {
		obj.SetAPIVersion("source.toolkit.fluxcd.io/v1")
	}
	if kind == "Kustomization" {
		obj.SetAPIVersion("kustomize.toolkit.fluxcd.io/v1")
	}
	if kind == "HelmRelease" {
		obj.SetAPIVersion("helm.toolkit.fluxcd.io/v2")
	}
	obj.SetKind(kind)
	return obj
}

// Returning an error lets the work queue back off. API errors can include
// submitted values, so never give controller-runtime their raw text.
func runOnce(ctx context.Context, req ctrl.Request, fn func(context.Context, client.ObjectKey) error) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return diagnostic("reconcile", fn(ctx, req.NamespacedName))
}

func main() {
	ctrl.SetLogger(logr.FromSlogHandler(slog.Default().Handler()))
	if err := run(ctrl.SetupSignalHandler()); err != nil {
		log.Fatal(err)
	}
}

// Controller-runtime creates watch informers lazily. Register every watched
// kind before startup so readiness cannot pass with only the indexed caches.
func setupController(ctx context.Context, mgr ctrl.Manager, kind string, r reconcile.Reconciler, dependencies map[string]handler.EventHandler) error {
	primary := resource(kind)
	builder := ctrl.NewControllerManagedBy(mgr).For(primary)
	watched := []*object{primary}
	for name, h := range dependencies {
		dep := resource(name)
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

func run(ctx context.Context) error {
	if len(os.Args) != 3 || os.Args[2] == "" {
		return errors.New("expected controller name and workload namespace")
	}
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return errors.New("in-cluster configuration unavailable")
	}
	period := 10 * time.Minute
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Cache:                  cache.Options{DefaultNamespaces: map[string]cache.Config{os.Args[2]: {}}, SyncPeriod: &period, ReaderFailOnMissingInformer: true},
		Client:                 client.Options{Cache: &client.CacheOptions{Unstructured: true}},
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
	switch os.Args[1] {
	case "provision":
		if err := setupProvision(ctx, mgr); err != nil {
			return err
		}
	case "network":
		if err := setupNetwork(ctx, mgr); err != nil {
			return err
		}
	case "application":
		if err := setupApplication(ctx, mgr); err != nil {
			return err
		}
		if err := setupPermission(ctx, mgr); err != nil {
			return err
		}
	default:
		return errors.New("unknown controller")
	}
	return mgr.Start(ctx)
}
