package main

import (
	"cmp"
	"context"
	"maps"
	"reflect"

	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/core/definitions"
	"github.com/theking90000/chomage/distribution"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

// Helm needs the original chart archive. Flux extracts the same digest for
// Kustomize with only crds/*.yaml included. Workload installers have no
// permission to install or change cluster-wide resource definitions.
func (c applicationController) reconcileDefinitions(ctx context.Context, app *object, instance string, r coreapi.Registry, path, digest string) (string, error) {
	name, uid := app.GetName(), string(app.GetUID())
	pkg := source.Application(app.Object).Package
	registry := pkg.Registry
	publisher := r.Publisher(pkg)
	labels := map[string]string{coreapi.ApplicationLabel: name, coreapi.ApplicationUIDLabel: uid, "chomage.dev/instance": instance, coreapi.RegistryLabel: registry}
	keys := []client.ObjectKey{
		{Namespace: app.GetNamespace(), Name: cmp.Or(publisher, definitions.Name(name))},
		{Namespace: app.GetNamespace(), Name: definitions.Name(name)},
	}
	src, sync := controller.Resource("OCIRepository"), controller.Resource("Kustomization")
	specs := []fields{definitions.Source(path, digest, registry, r.Credential), definitions.Sync(name, uid, instance, publisher)}
	objects := []*object{src, sync}
	missing := [2]bool{}
	// Check both identities before changing the source behind a live sync.
	for i, o := range objects {
		err := c.live.Get(ctx, keys[i], o)
		if apierrors.IsNotFound(err) {
			missing[i] = true
			continue
		}
		if err != nil {
			return "", controller.Diagnostic("read-definition-source", err)
		}
		if o.GetDeletionTimestamp() != nil || !ownedByApplication(o, app) || len(o.GetOwnerReferences()) != 1 {
			return "DefinitionOwnershipConflict", nil
		}
	}
	changed := false
	for i, o := range objects {
		var err error
		if missing[i] {
			o.SetName(keys[i].Name)
			o.SetNamespace(keys[i].Namespace)
			o.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: distribution.APIVersion("Application"), Kind: "Application", Name: name, UID: app.GetUID(), Controller: new(true)}})
			o.SetLabels(labels)
			o.Object["spec"] = specs[i]
			err = c.Create(ctx, o)
		} else if !reflect.DeepEqual(o.Object["spec"], specs[i]) || !maps.Equal(o.GetLabels(), labels) {
			o.SetLabels(labels)
			o.Object["spec"] = specs[i]
			err = c.Update(ctx, o)
		} else {
			continue
		}
		if err != nil {
			return "", controller.Diagnostic("write-definition-source", err)
		}
		changed = true
	}
	if changed {
		return "WaitingForDefinitions", nil
	}
	if definitions.Ready(src.Object, sync.Object, digest) {
		return "", nil
	}
	for _, o := range objects {
		switch source.Health(o.Object) {
		case source.Stalled, source.Failed:
			return "DefinitionsFailed", nil
		}
	}
	return "WaitingForDefinitions", nil
}

func (c applicationController) resolve(ctx context.Context, app *object, instance string, a coreapi.Application, r coreapi.Registry, path string) (coreapi.Application, string, string, error) {
	name, uid := app.GetName(), string(app.GetUID())
	key := client.ObjectKey{Namespace: app.GetNamespace(), Name: definitions.PackageName(name)}
	o := controller.Resource("OCIRepository")
	err := c.live.Get(ctx, key, o)
	missing := apierrors.IsNotFound(err)
	labels := map[string]string{coreapi.ApplicationLabel: name, coreapi.ApplicationUIDLabel: uid, "chomage.dev/instance": instance, coreapi.RegistryLabel: a.Package.Registry}
	spec := definitions.PackageSource(a, r, path)
	switch {
	case missing:
		o.SetName(key.Name)
		o.SetNamespace(key.Namespace)
		o.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: distribution.APIVersion("Application"), Kind: "Application", Name: name, UID: app.GetUID(), Controller: new(true)}})
	case err != nil:
		return a, "", "PackageUnavailable", controller.Diagnostic("read-package", err)
	case !ownedByApplication(o, app) || len(o.GetOwnerReferences()) != 1 || o.GetDeletionTimestamp() != nil:
		return a, "", "PackageOwnershipConflict", nil
	case reflect.DeepEqual(o.Object["spec"], spec) && maps.Equal(o.GetLabels(), labels):
		resolved, reads, reason := definitions.ResolvePackage(o.Object, name, uid, instance, a, r)
		if reason == "WaitingForPackage" && (source.Health(o.Object) == source.Failed || source.Health(o.Object) == source.Stalled) {
			reason = "PackageUnavailable"
		}
		return resolved, reads, reason, nil
	}
	o.SetLabels(labels)
	o.Object["spec"] = spec
	if missing {
		err = c.Create(ctx, o)
	} else {
		err = c.Update(ctx, o)
	}
	if err != nil {
		return a, "", "PackageUnavailable", controller.Diagnostic("write-package", err)
	}
	return a, "", "WaitingForPackage", nil
}

func (c applicationController) readsReady(ctx context.Context, app *object, instance, registry, raw string) (bool, error) {
	rules, err := coreapi.RuntimeReads(raw, nil)
	if err != nil {
		return false, err
	}
	role, binding := flux.ReadGrant(instance, app.GetName(), string(app.GetUID()), registry, rules)
	var got rbac.Role
	var bound rbac.RoleBinding
	key := client.ObjectKeyFromObject(role)
	if err := c.live.Get(ctx, key, &got); err != nil {
		return false, client.IgnoreNotFound(err)
	}
	if err := c.live.Get(ctx, key, &bound); err != nil {
		return false, client.IgnoreNotFound(err)
	}
	return got.DeletionTimestamp == nil && bound.DeletionTimestamp == nil && maps.Equal(got.Labels, role.Labels) && maps.Equal(bound.Labels, binding.Labels) && reflect.DeepEqual(got.Rules, role.Rules) && bound.RoleRef == binding.RoleRef && reflect.DeepEqual(bound.Subjects, binding.Subjects), nil
}
