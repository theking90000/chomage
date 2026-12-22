package main

import (
	"context"
	"errors"
	"testing"

	core "k8s.io/api/core/v1"
	rbac "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

const (
	workloadInstance = "11223344-5566-7788-9900-aabbccddeeff"
	workloadUID      = "3503924c-5577-4133-9ca1-939a2263ebea"
)

func fakeWorkloads(t *testing.T, writes *int, objects ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	if core.AddToScheme(scheme) != nil || rbac.AddToScheme(scheme) != nil {
		t.Fatal("failed to register scheme")
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			*writes++
			obj.SetUID("synthetic")
			return c.Create(ctx, obj, opts...)
		},
		Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
			*writes++
			options := (&client.DeleteOptions{}).ApplyOptions(opts)
			pre := options.Preconditions
			if pre == nil || pre.UID == nil || *pre.UID != obj.GetUID() || pre.ResourceVersion == nil || *pre.ResourceVersion != obj.GetResourceVersion() {
				t.Fatal("unconditional withdrawal")
			}
			return c.Delete(ctx, obj, opts...)
		},
	}).Build()
}

func TestIsolatedWorkloadLifecycle(t *testing.T) {
	ctx := t.Context()
	writes := 0
	c := fakeWorkloads(t, &writes)
	apps := map[string]coreapi.Application{"web": {Namespace: coreapi.IsolatedNamespace}}
	uids := map[string]string{"web": workloadUID}
	target := coreapi.ApplicationNamespace("web")
	installer := client.ObjectKey{Namespace: coreapi.DefaultWorkloads, Name: target}
	runtime := client.ObjectKey{Namespace: target, Name: coreapi.ApplicationAccount(workloadUID)}
	binding := client.ObjectKey{Namespace: target, Name: coreapi.ApplicationInstaller}
	reconcile := func() {
		t.Helper()
		if err := reconcileWorkloads(ctx, c, c, workloadInstance, apps, uids); err != nil {
			t.Fatal(err)
		}
	}
	reconcile()
	var role rbac.RoleBinding
	if err := c.Get(ctx, binding, &role); err != nil || role.RoleRef.Name != flux.IsolatedInstaller || role.Subjects[0].Name != target {
		t.Fatal("missing installer grant", err)
	}
	var account core.ServiceAccount
	if err := c.Get(ctx, runtime, &account); err != nil || account.AutomountServiceAccountToken == nil || *account.AutomountServiceAccountToken {
		t.Fatal("missing restricted runtime", err)
	}
	writes = 0
	reconcile()
	if writes != 0 {
		t.Fatal("converged boundary changed")
	}
	release := controller.Resource("HelmRelease")
	release.SetNamespace(coreapi.DefaultWorkloads)
	release.SetName("web")
	release.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: intent.APIVersion("Application"), Kind: "Application", Name: "web", UID: workloadUID, Controller: new(true)}})
	release.Object["spec"] = map[string]any{"serviceAccountName": target, "storageNamespace": target, "targetNamespace": target}
	if err := c.Create(ctx, release); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx, &role, client.Preconditions{UID: &role.UID, ResourceVersion: &role.ResourceVersion}); err != nil {
		t.Fatal(err)
	}
	writes = 0
	reconcile()
	if writes != 1 {
		t.Fatal("missing installer binding was not repaired")
	}
	uids["web"] = "0460cce2-2ccf-412d-8fe1-85d8d85bd583"
	writes = 0
	reconcile()
	if writes != 0 {
		t.Fatal("replaced installer while release still exists")
	}
	if err := c.Delete(ctx, release, client.Preconditions{UID: new(release.GetUID()), ResourceVersion: new(release.GetResourceVersion())}); err != nil {
		t.Fatal(err)
	}
	reconcile()
	if err := c.Get(ctx, runtime, &core.ServiceAccount{}); !apierrors.IsNotFound(err) {
		t.Fatal("old runtime survived", err)
	}
	reconcile()
	if err := c.Get(ctx, installer, &account); err != nil || account.Labels[coreapi.ApplicationUIDLabel] != uids["web"] {
		t.Fatal("replacement installer mismatch", err)
	}
	delete(apps, "web")
	reconcile()
	if err := c.Get(ctx, installer, &core.ServiceAccount{}); !apierrors.IsNotFound(err) {
		t.Fatal("removed installation retained access", err)
	}
	if err := c.Get(ctx, client.ObjectKey{Name: target}, &core.Namespace{}); err != nil {
		t.Fatal("namespace removed", err)
	}
}

func TestSharedWorkloadOwnership(t *testing.T) {
	ctx := t.Context()
	writes := 0
	c := fakeWorkloads(t, &writes)
	apps := map[string]coreapi.Application{"one": {Namespace: "git"}, "two": {Namespace: "git"}}
	target := coreapi.WorkloadPrefix + "git"
	run := func() error { return reconcileWorkloads(ctx, c, c, workloadInstance, apps, nil) }
	if err := run(); err != nil {
		t.Fatal(err)
	}
	delete(apps, "one")
	writes = 0
	if err := run(); err != nil || writes != 0 {
		t.Fatal("withdrawal affected remaining tenant", err)
	}
	var role rbac.RoleBinding
	if err := c.Get(ctx, client.ObjectKey{Namespace: target, Name: coreapi.ApplicationInstaller}, &role); err != nil {
		t.Fatal(err)
	}
	role.Subjects[0].Name = "foreign"
	if err := c.Update(ctx, &role); err != nil {
		t.Fatal(err)
	}
	delete(apps, "two")
	if err := run(); err == nil || writes != 0 {
		t.Fatal("accepted a foreign subject", err)
	}
}

func TestWorkloadInterruptedCreation(t *testing.T) {
	ctx := t.Context()
	writes := 0
	c := fakeWorkloads(t, &writes)
	apps := map[string]coreapi.Application{"web": {Namespace: coreapi.IsolatedNamespace}}
	uids := map[string]string{"web": workloadUID}
	target := coreapi.ApplicationNamespace("web")
	broken := interceptor.NewClient(c.(client.WithWatch), interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if obj.GetNamespace() == target && obj.GetName() == coreapi.ApplicationAccount(workloadUID) {
				return errors.New("interrupted")
			}
			return c.Create(ctx, obj, opts...)
		},
	})
	if err := reconcileWorkloads(ctx, c, broken, workloadInstance, apps, uids); err == nil {
		t.Fatal("expected interruption")
	}
	if err := c.Get(ctx, client.ObjectKey{Namespace: coreapi.DefaultWorkloads, Name: target}, &core.ServiceAccount{}); !apierrors.IsNotFound(err) {
		t.Fatal("activated installer before runtime", err)
	}
	if err := reconcileWorkloads(ctx, c, c, workloadInstance, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, client.ObjectKey{Namespace: target, Name: coreapi.ApplicationInstaller}, &rbac.RoleBinding{}); !apierrors.IsNotFound(err) {
		t.Fatal("left a dormant binding", err)
	}
}

func TestForeignWorkloadNamespace(t *testing.T) {
	ctx := t.Context()
	writes := 0
	target := coreapi.WorkloadPrefix + coreapi.DefaultNamespace
	c := fakeWorkloads(t, &writes, &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: target, UID: "other"}})
	if err := reconcileWorkloads(ctx, c, c, workloadInstance, nil, nil); err == nil || writes != 0 {
		t.Fatal("adopted existing namespace", err)
	}
}
