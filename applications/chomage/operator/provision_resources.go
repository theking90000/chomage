package main

import (
	"context"
	"errors"
	"reflect"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/configuration/intent"
)

var (
	errBindingConflict  = errors.New("installer binding conflict")
	errBoundaryConflict = errors.New("application boundary conflict")
)

type applicationBoundary struct {
	namespace, installer, runtime, pullSecret, binding *object
}

func boundary(key client.ObjectKey, uid, pull string) applicationBoundary {
	const rbac = "rbac.authorization.k8s.io"
	identity := intent.IdentityForApplication(key.Name, uid)
	target := identity.Namespace
	child := func(kind, ns, name string) *object {
		version := "v1"
		if kind == "RoleBinding" {
			version = rbac + "/v1"
		}
		obj := &object{Object: fields{"apiVersion": version, "kind": kind}}
		obj.SetName(name)
		obj.SetNamespace(ns)
		labels := map[string]string{ownerLabel: intent.Provisioner, intent.ApplicationLabel: key.Name}
		if kind == "Namespace" {
			labels["pod-security.kubernetes.io/enforce"] = "restricted"
			labels["pod-security.kubernetes.io/audit"] = "restricted"
		} else {
			labels[intent.ApplicationUIDLabel] = uid
		}
		obj.SetLabels(labels)
		if kind == "ServiceAccount" {
			obj.Object["automountServiceAccountToken"] = false
		}
		return obj
	}
	b := applicationBoundary{
		namespace:  child("Namespace", "", target),
		installer:  child("ServiceAccount", key.Namespace, identity.Installer),
		runtime:    child("ServiceAccount", target, identity.Runtime),
		pullSecret: child("Secret", target, intent.ApplicationPullSecret),
		binding:    child("RoleBinding", target, intent.ApplicationInstaller),
	}
	if pull != "" {
		b.runtime.Object["imagePullSecrets"] = []any{fields{"name": intent.ApplicationPullSecret}}
		b.pullSecret.Object["type"] = dockerType
		b.pullSecret.Object["data"] = fields{dockerKey: pull}
	}
	b.binding.Object["roleRef"] = fields{"apiGroup": rbac, "kind": "ClusterRole", "name": intent.ApplicationInstallerRole}
	b.binding.Object["subjects"] = []any{fields{"kind": "ServiceAccount", "namespace": key.Namespace, "name": identity.Installer}}
	return b
}

func ownedChild(o *object, name, uid string) bool {
	labels := o.GetLabels()
	return o.GetUID() != "" && o.GetResourceVersion() != "" && o.GetDeletionTimestamp() == nil && len(o.GetOwnerReferences()) == 0 &&
		labels[ownerLabel] == intent.Provisioner && labels[intent.ApplicationLabel] == name && labels[intent.ApplicationUIDLabel] == uid
}

// Check every object before changing the boundary. An unknown read or a
// foreign object is never authority to grant rights or remove credentials.
func (p provisioner) observe(ctx context.Context, want *object) (*object, error) {
	current := &object{}
	current.SetGroupVersionKind(want.GroupVersionKind())
	err := p.live.Get(ctx, client.ObjectKeyFromObject(want), current)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, diagnostic("read-"+want.GetKind(), err)
	}
	labels := want.GetLabels()
	if !ownedChild(current, labels[intent.ApplicationLabel], labels[intent.ApplicationUIDLabel]) ||
		(want.GetKind() == "Namespace" || want.GetKind() == "RoleBinding") && !matchesChild(want, current) {
		if want.GetKind() == "RoleBinding" {
			return nil, errBindingConflict
		}
		return nil, errBoundaryConflict
	}
	return current, nil
}

func matchesChild(want, live *object) bool {
	if live == nil {
		return false
	}
	if want.GetKind() == "Namespace" {
		for key, value := range want.GetLabels() {
			if live.GetLabels()[key] != value {
				return false
			}
		}
		return true
	}
	if !reflect.DeepEqual(live.GetLabels(), want.GetLabels()) {
		return false
	}
	for _, key := range []string{"roleRef", "subjects", "automountServiceAccountToken", "imagePullSecrets", "type", "data"} {
		if !reflect.DeepEqual(live.Object[key], want.Object[key]) {
			return false
		}
	}
	return true
}

func (p provisioner) ensure(ctx context.Context, want, live *object) (*object, error) {
	if matchesChild(want, live) {
		return live, nil
	}
	update := want.DeepCopy()
	if live == nil {
		if err := p.Create(ctx, update); err != nil {
			return nil, diagnostic("create-"+want.GetKind(), err)
		}
	} else {
		if want.GetKind() == "Namespace" || want.GetKind() == "RoleBinding" {
			return nil, errBoundaryConflict
		}
		update.SetResourceVersion(live.GetResourceVersion())
		update.SetUID(live.GetUID())
		if err := p.Update(ctx, update); err != nil {
			return nil, diagnostic("update-"+want.GetKind(), err)
		}
	}
	labels := want.GetLabels()
	if !ownedChild(update, labels[intent.ApplicationLabel], labels[intent.ApplicationUIDLabel]) || !matchesChild(want, update) {
		return nil, errors.New("application boundary write unconfirmed")
	}
	return update, nil
}

func (p provisioner) deleteChild(ctx context.Context, o *object) error {
	if o == nil {
		return nil
	}
	uid, rv := o.GetUID(), o.GetResourceVersion()
	if err := p.Delete(ctx, o, client.Preconditions{UID: &uid, ResourceVersion: &rv}); err != nil {
		return diagnostic("delete-"+o.GetKind(), client.IgnoreNotFound(err))
	}
	current, err := p.observe(ctx, o)
	if err != nil {
		return err
	}
	if current != nil {
		return errors.New("application resource deletion unconfirmed")
	}
	return nil
}

// Inspect the whole namespace before granting or withdrawing any access.
// The caller already checked the installer in the declaration namespace.
func (p provisioner) observeBoundary(ctx context.Context, b applicationBoundary) (map[*object]*object, error) {
	observed := map[*object]*object{}
	for _, want := range []*object{b.namespace, b.pullSecret, b.runtime, b.binding} {
		current, err := p.observe(ctx, want)
		if err != nil {
			return nil, err
		}
		observed[want] = current
	}
	return observed, nil
}

// Mark the installer ready only after the runtime identity and its isolation
// are complete. If interrupted, a watched installer survives to drive repair.
func (p provisioner) install(ctx context.Context, b applicationBoundary, installer, app *object, revision string) error {
	// Report failures only on an installer already verified for this UID.
	// Never create an account to report a conflict.
	fail := func(cause error) error {
		if installer != nil {
			if err := p.installerProblem(ctx, installer, cause); err != nil {
				return err
			}
		}
		return cause
	}
	observed, err := p.observeBoundary(ctx, b)
	if err != nil {
		return fail(err)
	}
	// A pre-existing release must not acquire our installer simply because
	// somebody later declares an Application with the same name.
	if installer == nil || observed[b.binding] == nil {
		release := resource("HelmRelease")
		err := p.live.Get(ctx, client.ObjectKeyFromObject(app), release)
		if err != nil && !apierrors.IsNotFound(err) {
			return fail(diagnostic("verify-release", err))
		}
		if err == nil && (!ownedRelease(release, app) || specString(release, "serviceAccountName") != b.installer.GetName()) {
			return fail(errBoundaryConflict)
		}
	}
	// A stale queue item must not restore a runtime identity for an
	// Application that has been deleted or replaced.
	fresh := resource("Application")
	if err := p.live.Get(ctx, client.ObjectKeyFromObject(app), fresh); err != nil {
		return fail(diagnostic("verify-application", err))
	}
	if fresh.GetUID() != app.GetUID() || fresh.GetGeneration() != app.GetGeneration() || fresh.GetDeletionTimestamp() != nil {
		return errors.New("application changed during provisioning")
	}
	if installer == nil {
		installer, err = p.ensure(ctx, b.installer, nil)
		if err != nil {
			return err
		}
	}
	// Create the pull credential before referencing it and remove it only
	// after the runtime account stops referencing it.
	required := []*object{b.namespace}
	private := b.pullSecret.Object["data"] != nil
	if private {
		required = append(required, b.pullSecret)
	}
	for _, want := range append(required, b.runtime, b.binding) {
		if _, err := p.ensure(ctx, want, observed[want]); err != nil {
			return fail(err)
		}
	}
	if !private {
		if err := p.deleteChild(ctx, observed[b.pullSecret]); err != nil {
			return fail(err)
		}
	}
	labels := b.installer.GetLabels()
	labels[readyLabel] = revision
	b.installer.SetLabels(labels)
	_, err = p.ensure(ctx, b.installer, installer)
	return err
}

func (p provisioner) installerProblem(ctx context.Context, installer *object, err error) error {
	problem := "ProvisioningUnconfirmed"
	var retry retryError
	switch {
	case errors.Is(err, errBindingConflict):
		problem = "InstallerBindingConflict"
	case errors.Is(err, errBoundaryConflict):
		problem = "ProvisioningConflict"
	case errors.As(err, &retry) && (retry.reason == "Forbidden" || retry.reason == "Unauthorized"):
		problem = "ProvisioningDenied"
	}
	labels := installer.GetLabels()
	if labels[problemLabel] == problem && labels[readyLabel] == "" {
		return nil
	}
	delete(labels, readyLabel)
	labels[problemLabel] = problem
	// Preserve the observed resourceVersion and all other fields.
	installer.SetLabels(labels)
	return diagnostic("report-installer", p.Update(ctx, installer))
}

// Never remove the namespace. Releasing the installer last leaves a durable
// way to find the old UID's account even if cleanup has to be resumed.
func (p provisioner) remove(ctx context.Context, b applicationBoundary, installer *object) error {
	observed, err := p.observeBoundary(ctx, b)
	if err != nil {
		return err
	}
	for _, want := range []*object{b.binding, b.runtime, b.pullSecret} {
		if err := p.deleteChild(ctx, observed[want]); err != nil {
			return err
		}
	}
	return p.deleteChild(ctx, installer)
}
