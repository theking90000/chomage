package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"time"

	core "k8s.io/api/core/v1"
	v1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/flux/release"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

const (
	instanceLabel = "chomage.dev/instance"
	ownerLabel    = "chomage.dev/owner"
)

type reconciler struct {
	live      client.Reader
	api       client.Writer
	namespace string
	fetch     func(context.Context, intent.Registry, intent.Application, string, []byte) ([]string, error)
	cache     map[string]chart
}

// Group ownership is a property of the whole selection. Reconsider it
// together, including changes to get-only approvals and registry credentials.
func main() {
	controller.Main(catalog.Controller, func(_ context.Context, mgr ctrl.Manager) error {
		if err := v1.AddToScheme(mgr.GetScheme()); err != nil {
			return err
		}
		if err := mgr.AddReadyzCheck("ping", healthz.Ping); err != nil {
			return err
		}
		c := reconciler{live: mgr.GetAPIReader(), api: mgr.GetClient(), namespace: os.Args[1], fetch: release.ChartDefinitions}
		return mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
			wait.UntilWithContext(ctx, func(ctx context.Context) {
				ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
				defer cancel()
				if err := c.reconcile(ctx); err != nil {
					ctrl.LoggerFrom(ctx).Error(controller.Diagnostic("extensions", err), "Cannot reconcile Application APIs")
				}
			}, 30*time.Second)
			return nil
		}))
	})
}

func (c *reconciler) get(ctx context.Context, name string, obj client.Object) error {
	return c.live.Get(ctx, client.ObjectKey{Namespace: c.namespace, Name: name}, obj)
}

type approvals struct {
	providers, registries core.ConfigMap
	instance              string
}

func (c *reconciler) approvals(ctx context.Context) (approvals, error) {
	var a approvals
	if err := c.get(ctx, catalog.Approvals, &a.providers); err != nil {
		return a, err
	}
	if err := c.get(ctx, intent.RegistryApprovals, &a.registries); err != nil {
		return a, err
	}
	a.instance = a.providers.Labels[instanceLabel]
	if !controller.BootstrapOwned(&a.providers) || !controller.BootstrapOwned(&a.registries) || a.registries.Labels[instanceLabel] != a.instance {
		return a, errors.New("invalid approvals")
	}
	return a, nil
}

func (c *reconciler) reconcile(ctx context.Context) error {
	a, err := c.approvals(ctx)
	if err != nil {
		return err
	}
	var out core.ConfigMap
	if err := c.get(ctx, catalog.Observations, &out); err != nil {
		return err
	}
	if !controller.BootstrapOwned(&out) || out.Labels[instanceLabel] != a.instance {
		return errors.New("invalid observation target")
	}
	var apps unstructured.UnstructuredList
	apps.SetGroupVersionKind(controller.Resource("ApplicationList").GroupVersionKind())
	if err := c.live.List(ctx, &apps, client.InNamespace(c.namespace)); err != nil {
		return err
	}
	if apps.GetContinue() != "" {
		return errors.New("incomplete Application list")
	}
	// Bound concurrent archive inspection without serializing unrelated pulls.
	discovered := make([]*provider, len(apps.Items))
	workqueue.ParallelizeUntil(ctx, 3, len(discovered), func(i int) {
		app := &apps.Items[i]
		if app.GetName() != intent.PlatformName && app.GetDeletionTimestamp() == nil {
			discovered[i] = c.discover(ctx, a, app)
		}
	})
	if err := ctx.Err(); err != nil {
		return err
	}
	providers := map[string]*provider{}
	next := map[string]chart{}
	for _, p := range discovered {
		if p == nil {
			continue
		}
		providers[p.name] = p
		if p.Reason == "" {
			next[p.name] = p.chart
		}
	}
	// Keep only the current verified digest of each live Application.
	c.cache = next
	if err := c.definitions(ctx, a, providers); err != nil {
		return err
	}
	data := map[string]string{}
	for name, p := range providers {
		raw, err := json.Marshal(p.Observation)
		if err != nil {
			return err
		}
		data[name] = string(raw)
	}
	if maps.Equal(out.Data, data) {
		return nil
	}
	patch := client.MergeFromWithOptions(out.DeepCopy(), client.MergeFromWithOptimisticLock{})
	out.Data = data
	return c.api.Patch(ctx, &out, patch)
}
