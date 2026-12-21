package main

import (
	"context"
	"errors"
	"strconv"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/theking90000/chomage/configuration/intent"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
)

const (
	ownerLabel    = "chomage.dev/owner"
	instanceLabel = "chomage.dev/instance"
	readyLabel    = "chomage.dev/ready"
	problemLabel  = "chomage.dev/provisioning"
)

type provisioner struct {
	client.Client
	live client.Reader
}

func setupProvision(ctx context.Context, mgr ctrl.Manager) error {
	p := provisioner{Client: mgr.GetClient(), live: mgr.GetAPIReader()}
	if err := ctrl.NewControllerManagedBy(mgr).For(resource("Registry")).Complete(reconcile.Func(p.registryStatus)); err != nil {
		return err
	}
	return watchApplications(ctx, mgr, p, map[string]handler.EventHandler{})
}

func registryRevision(registry *object) string {
	return string(registry.GetUID()) + "-" + strconv.FormatInt(registry.GetGeneration(), 10)
}

func installerReady(installer, app, registry *object) bool {
	uid := string(app.GetUID())
	identity := intent.IdentityForApplication(app.GetName(), uid)
	return uid != "" && registry.GetUID() != "" && ownedChild(installer, app.GetName(), uid) &&
		installer.GetNamespace() == app.GetNamespace() && installer.GetName() == identity.Installer &&
		installer.GetLabels()[problemLabel] == "" && installer.GetLabels()[readyLabel] == registryRevision(registry)
}

func (p provisioner) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if req.Name == intent.PlatformName || !intent.Name(req.Name) || len(req.Name) > 48 {
		return ctrl.Result{}, nil
	}
	var waitingForHelm bool
	err := runOnce(ctx, req, func(ctx context.Context, key client.ObjectKey) error {
		var err error
		waitingForHelm, err = p.reconcile(ctx, key)
		return err
	})
	if err != nil || !waitingForHelm {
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
		if !ordinaryApplication(app, a) {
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
	target := intent.IdentityForApplication(key.Name, string(app.GetUID())).Installer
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
			return false, p.remove(ctx, old, installer)
		}
	} else {
		if !active {
			return false, nil
		}
		installer = nil
	}
	desired := boundary(key, string(app.GetUID()), pull)
	// Registry and installer watches handle changes. Cache resync checks
	// drift in workload namespaces without listing Secrets or workloads.
	return false, p.install(ctx, desired, installer, app, revision)
}
