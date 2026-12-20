package main

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"

	"github.com/theking90000/chomage/configuration/intent"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
)

const (
	ownerLabel    = "chomage.dev/owner"
	instanceLabel = "chomage.dev/instance"
	readyLabel    = "chomage.dev/ready"
)

type provisioner struct {
	client.Client
	live client.Reader
}

func setupProvision(ctx context.Context, mgr ctrl.Manager) error {
	p := provisioner{Client: mgr.GetClient(), live: mgr.GetAPIReader()}
	// A surviving installer identifies work to finish even if the Application
	// disappeared during a restart. No watch on workload namespaces or Secrets.
	return setupController(ctx, mgr, "Application", p, map[string]handler.EventHandler{
		"ServiceAccount": handler.EnqueueRequestsFromMapFunc(func(_ context.Context, sa client.Object) []ctrl.Request {
			name, ok := strings.CutPrefix(sa.GetName(), intent.ApplicationPrefix)
			if !ok || !intent.Name(name) {
				return nil
			}
			return []ctrl.Request{{NamespacedName: client.ObjectKey{Namespace: sa.GetNamespace(), Name: name}}}
		}),
	})
}

func registryRevision(registry *object) string {
	return string(registry.GetUID()) + "-" + strconv.FormatInt(registry.GetGeneration(), 10)
}

func installerReady(installer, app, registry *object) bool {
	labels := installer.GetLabels()
	return installer.GetDeletionTimestamp() == nil && installer.GetUID() != "" && app.GetUID() != "" && registry.GetUID() != "" &&
		installer.GetNamespace() == app.GetNamespace() && installer.GetName() == intent.ApplicationNamespace(app.GetName()) &&
		labels[ownerLabel] == intent.Provisioner && labels[intent.ApplicationLabel] == app.GetName() &&
		labels[intent.ApplicationUIDLabel] == string(app.GetUID()) && labels[readyLabel] == registryRevision(registry)
}

func (p provisioner) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if intent.BootstrapApplication(req.Name) || !intent.Name(req.Name) || len(req.Name) > 48 {
		return ctrl.Result{}, nil
	}
	var again bool
	err := runOnce(ctx, req, func(ctx context.Context, key client.ObjectKey) error {
		var err error
		again, err = p.reconcile(ctx, key)
		return err
	})
	if err != nil || !again {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: time.Minute}, nil
}

func (p provisioner) reconcile(ctx context.Context, key client.ObjectKey) (bool, error) {
	app := resource("Application")
	err := p.live.Get(ctx, key, app)
	if err != nil && !apierrors.IsNotFound(err) {
		return false, diagnostic("read-application", err)
	}
	active := err == nil && app.GetDeletionTimestamp() == nil
	var revision, pull string
	if active {
		a := fluxsource.Application(app.Object)
		if !intent.UUID(string(app.GetUID())) || !intent.ValidApplication(key.Name, a.Package, a.Version) || a.Digest != "" {
			return false, nil
		}
		if _, valid := a.MachineReference(); !valid {
			return false, nil
		}
		revision, pull, err = p.registry(ctx, app, a.Package)
		if err != nil {
			return false, diagnostic("verify-registry", err)
		}
	}
	installer := resource("ServiceAccount")
	target := intent.ApplicationNamespace(key.Name)
	err = p.live.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: target}, installer)
	if err != nil && !apierrors.IsNotFound(err) {
		return false, diagnostic("read-installer", err)
	}
	if err == nil {
		uid := installer.GetLabels()[intent.ApplicationUIDLabel]
		if !intent.UUID(uid) || !ownedChild(installer, key.Name, uid) {
			return false, errors.New("unverified installer")
		}
		if !active || uid != string(app.GetUID()) {
			// Helm still needs the old installer and binding during uninstall.
			if err = p.live.Get(ctx, key, resource("HelmRelease")); !apierrors.IsNotFound(err) {
				return true, diagnostic("read-release", err)
			}
			old := boundary(key, uid, "")
			return true, p.remove(ctx, old, installer)
		}
	} else {
		if !active {
			return false, nil
		}
		installer = nil
	}
	desired := boundary(key, string(app.GetUID()), pull)
	return true, p.install(ctx, desired, installer, app, revision)
}
