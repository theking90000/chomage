// The updater discovers eligible releases and requests explicit editor transactions.
// Only the Application controller and Flux deliver published changes.
package main

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/integrations/flux/release"
)

type object = unstructured.Unstructured
type fields = map[string]any

func resource(kind string) *object {
	o := &object{}
	o.SetAPIVersion(distribution.APIVersion(strings.TrimSuffix(kind, "List")))
	o.SetKind(kind)
	return o
}

func main() {
	ctrl.SetLogger(logr.FromSlogHandler(slog.Default().Handler()))
	if err := run(ctrl.SetupSignalHandler()); err != nil {
		log.Fatal("updater unavailable, check bootstrap permissions and Kubernetes access")
	}
}

func run(ctx context.Context) error {
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return err
	}
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Cache:                  cache.Options{DefaultNamespaces: map[string]cache.Config{coreapi.DefaultWorkloads: {}}, ReaderFailOnMissingInformer: true},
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
	policy, app, registry := resource("UpdatePolicy"), resource("Application"), resource("Registry")
	repo, selection := imageResource("ImageRepository"), imageResource("ImagePolicy")
	for _, kind := range []*object{policy, app, registry, repo, selection} {
		informer, err := mgr.GetCache().GetInformer(ctx, kind)
		if err != nil {
			return err
		}
		if err := mgr.AddReadyzCheck(kind.GetKind(), func(*http.Request) error {
			if !informer.HasSynced() || informer.IsStopped() {
				return errors.New("watch cache unavailable")
			}
			return nil
		}); err != nil {
			return err
		}
	}
	c := controller{Client: mgr.GetClient(), live: mgr.GetAPIReader(), metadata: release.Metadata, verifyPlatform: release.VerifyPlatform}
	if err := ctrl.NewControllerManagedBy(mgr).For(registry).Complete(reconcile.Func(c.registryStatus)); err != nil {
		return err
	}
	enqueue := handler.EnqueueRequestsFromMapFunc(c.affected)
	if err := ctrl.NewControllerManagedBy(mgr).
		For(policy, builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Watches(app, enqueue).Watches(registry, enqueue).
		Owns(repo).Owns(selection).
		Complete(c); err != nil {
		return err
	}
	return mgr.Start(ctx)
}

// Cache reads are for queue lookups only. Reconciliation re-reads live intent.
func (c controller) affected(ctx context.Context, changed client.Object) []ctrl.Request {
	var policies unstructured.UnstructuredList
	policies.SetGroupVersionKind(resource("UpdatePolicyList").GroupVersionKind())
	if c.List(ctx, &policies, client.InNamespace(changed.GetNamespace())) != nil {
		return nil
	}
	gvk := changed.GetObjectKind().GroupVersionKind()
	var requests []ctrl.Request
	for i := range policies.Items {
		p := &policies.Items[i]
		names, _, _ := unstructured.NestedStringSlice(p.Object, "spec", "applications")
		if gvk.Group == coreapi.Group && gvk.Kind == "Application" && !slices.Contains(names, changed.GetName()) {
			continue
		}
		requests = append(requests, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(p)})
	}
	return requests
}
