// The access controller derives workload identities and grants from trusted
// Applications. Flux alone fetches charts, reconciles definitions and installs
// releases. Access to Git is a separate, bootstrap-owned grant.
package main

import (
	"context"
	"errors"
	"time"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/core/definitions"
	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

func main() {
	controller.Main(flux.AccessController, func(_ context.Context, mgr ctrl.Manager) error {
		if err := mgr.AddReadyzCheck("ping", healthz.Ping); err != nil {
			return err
		}
		// Revisit even get-only dependencies and grants whose parents disappeared.
		return mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
			wait.UntilWithContext(ctx, func(ctx context.Context) {
				ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
				defer cancel()
				if err := reconcileAccess(ctx, mgr.GetAPIReader(), mgr.GetClient()); err != nil {
					ctrl.LoggerFrom(ctx).Error(controller.Diagnostic("application-access", err), "Cannot reconcile Application access")
				}
			}, 15*time.Second)
			return nil
		}))
	})
}

func reconcileAccess(ctx context.Context, live client.Reader, api client.Writer) error {
	approvals, err := registryApprovals(ctx, live)
	if err != nil {
		return err
	}
	instance := approvals.Labels[flux.InstanceLabel]
	apps, uids, err := trustedApplications(ctx, live, instance)
	if err != nil {
		return err
	}
	// A missing workload identity can itself be the reason an API isn't ready.
	workloadErr := reconcileWorkloads(ctx, live, api, instance, apps, uids)
	get := func(ctx context.Context, version, kind, ns, name string) (map[string]any, error) {
		var obj unstructured.Unstructured
		obj.SetAPIVersion(version)
		obj.SetKind(kind)
		if err := live.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, &obj); err != nil {
			return nil, client.IgnoreNotFound(err)
		}
		return obj.Object, nil
	}
	selected, err := definitions.Discover(ctx, intent.DistributionCatalog(), get, inventory(live))
	if selected == nil {
		return errors.Join(workloadErr, err)
	}
	for _, d := range selected.ApplicationDefinitions() {
		if uids[d.Application] == "" {
			return errors.New("provider identity changed during discovery")
		}
	}
	return errors.Join(workloadErr, reconcileGrants(ctx, live, api, instance, apps, uids, selected, err == nil))
}

func inventory(live client.Reader) func(context.Context, string, string, string) ([]map[string]any, error) {
	return func(ctx context.Context, version, kind, ns string) ([]map[string]any, error) {
		var list unstructured.UnstructuredList
		list.SetAPIVersion(version)
		list.SetKind(kind + "List")
		if err := live.List(ctx, &list, client.InNamespace(ns)); err != nil {
			return nil, err
		}
		if list.GetContinue() != "" || list.GetRemainingItemCount() != nil && *list.GetRemainingItemCount() != 0 {
			return nil, errors.New("incomplete Application inventory")
		}
		items := make([]map[string]any, len(list.Items))
		for i := range list.Items {
			items[i] = list.Items[i].Object
		}
		return items, nil
	}
}

func registryApprovals(ctx context.Context, live client.Reader) (*core.ConfigMap, error) {
	var cm core.ConfigMap
	if err := live.Get(ctx, client.ObjectKey{Namespace: coreapi.DefaultWorkloads, Name: coreapi.RegistryApprovals}, &cm); err != nil {
		return nil, err
	}
	if !controller.BootstrapOwned(&cm) {
		return nil, errors.New("unverified Registry approvals")
	}
	return &cm, nil
}

func trustedApplications(ctx context.Context, live client.Reader, instance string) (map[string]coreapi.Application, map[string]string, error) {
	items, err := inventory(live)(ctx, intent.APIVersion("Application"), "Application", coreapi.DefaultWorkloads)
	if err != nil {
		return nil, nil, err
	}
	cm, err := registryApprovals(ctx, live)
	if err != nil {
		return nil, nil, err
	}
	if cm.Labels[flux.InstanceLabel] != instance {
		return nil, nil, errors.New("Registry approvals changed instance")
	}
	apps := map[string]coreapi.Application{}
	uids := map[string]string{}
	for _, item := range items {
		app := &unstructured.Unstructured{Object: item}
		name := app.GetName()
		if name == coreapi.PlatformName || app.GetDeletionTimestamp() != nil {
			continue
		}
		if !source.SyncedBy(item, flux.Binding, coreapi.DefaultSync) || !coreapi.UUID(string(app.GetUID())) {
			return nil, nil, errors.New("unverified Application")
		}
		d := source.Application(item)
		if !coreapi.ValidApplication(name, d.Package, d.Version) || !coreapi.ValidNamespace(d.Namespace) || d.Digest != "" && !coreapi.Digest(d.Digest) {
			return nil, nil, errors.New("invalid Application")
		}
		registry := controller.Resource("Registry")
		if err := live.Get(ctx, client.ObjectKey{Namespace: coreapi.DefaultWorkloads, Name: d.Package.Registry}, registry); err != nil {
			if apierrors.IsNotFound(err) {
				continue
			}
			return nil, nil, err
		}
		r := coreapi.Registry{Repository: controller.SpecString(registry, "repository"), Credential: controller.SpecString(registry, "credential")}
		if spec, _ := registry.Object["spec"].(map[string]any); !r.Valid() || spec["credential"] != nil && r.Credential == "" {
			continue
		}
		if registry.GetDeletionTimestamp() != nil || !source.SyncedBy(registry.Object, flux.Binding, coreapi.DefaultSync) || !coreapi.ApprovedRegistry(cm.Data, d.Package.Registry, r) {
			continue
		}
		if _, ok := r.Path(d.Package); !ok {
			return nil, nil, errors.New("invalid Application chart path")
		}
		apps[name] = d
		uids[name] = string(app.GetUID())
	}
	return apps, uids, nil
}
