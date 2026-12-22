package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes/controller"
)

// apps is the complete selection from trusted Registries. An incomplete
// Application, Registry or release inventory cannot authorize withdrawal.
func reconcileWorkloads(ctx context.Context, live client.Reader, api client.Writer, instance string, apps map[string]coreapi.Application, uids map[string]string) error {
	if !coreapi.UUID(instance) {
		return errors.New("invalid workload instance")
	}
	targets := map[string]string{coreapi.WorkloadPrefix + coreapi.DefaultNamespace: ""}
	for name, a := range apps {
		if name == coreapi.PlatformName {
			continue
		}
		if !coreapi.ApplicationName(name) || !coreapi.ValidNamespace(a.Namespace) {
			return errors.New("invalid workload target")
		}
		var uid string
		if a.Namespace == coreapi.IsolatedNamespace {
			uid = uids[name]
			if !coreapi.UUID(uid) {
				return errors.New("missing isolated Application identity")
			}
		}
		targets[a.WorkloadNamespace(name)] = uid
	}

	// Retain namespaces, including the ones left by a previous interrupted
	// pass. An installer may be absent while its binding still needs cleanup.
	var spaces core.NamespaceList
	if err := live.List(ctx, &spaces, client.MatchingLabels{flux.OwnerLabel: intent.WorkloadOwner, flux.InstanceLabel: instance}); err != nil {
		return err
	}
	if spaces.Continue != "" || spaces.RemainingItemCount != nil && *spaces.RemainingItemCount != 0 {
		return errors.New("incomplete workload namespace inventory")
	}
	all := maps.Clone(targets)
	for i := range spaces.Items {
		target := spaces.Items[i].Name
		if _, ok := targets[target]; ok {
			continue
		}
		name, ok := strings.CutPrefix(target, coreapi.ApplicationPrefix)
		if !ok {
			name, ok = strings.CutPrefix(target, coreapi.WorkloadPrefix)
		}
		if ok && coreapi.ApplicationName(name) {
			all[target] = ""
		}
	}
	var releases unstructured.UnstructuredList
	releases.SetAPIVersion("helm.toolkit.fluxcd.io/v2")
	releases.SetKind("HelmReleaseList")
	if err := live.List(ctx, &releases, client.InNamespace(coreapi.DefaultWorkloads)); err != nil {
		return err
	}
	if releases.GetContinue() != "" || releases.GetRemainingItemCount() != nil && *releases.GetRemainingItemCount() != 0 {
		return errors.New("incomplete HelmRelease inventory")
	}
	// Even a deleting or foreign release can still consume an installer.
	// Only repair a missing grant when every existing consumer is verified.
	users := map[string]bool{}
	for i := range releases.Items {
		release := &releases.Items[i]
		name := release.GetName()
		ref := metav1.GetControllerOf(release)
		app, trusted := apps[name]
		trusted = trusted && ref != nil && ref.APIVersion == intent.APIVersion("Application") && ref.Kind == "Application" && ref.Name == name && ref.UID != "" && string(ref.UID) == uids[name]
		expected := app.WorkloadNamespace(name)
		for _, field := range []string{"serviceAccountName", "targetNamespace", "storageNamespace"} {
			target := controller.SpecString(release, field)
			valid, seen := users[target]
			users[target] = (!seen || valid) && trusted && expected == target
		}
	}
	var problems []error
	for _, target := range slices.Sorted(maps.Keys(all)) {
		uid, active := targets[target]
		verified, used := users[target]
		if used && (!active || !verified) {
			continue
		}
		if err := reconcileBoundary(ctx, live, api, instance, target, uid, active, used); err != nil {
			problems = append(problems, fmt.Errorf("workload %s, %w", target, err))
		}
	}
	return errors.Join(problems...)
}

// A binding carries the isolated Application UID from creation until its
// last installer and runtime have been retired. Replacements never reuse it.
func reconcileBoundary(ctx context.Context, live client.Reader, api client.Writer, instance, target, uid string, active, used bool) error {
	binding, err := boundaryObject(ctx, live, "rbac.authorization.k8s.io/v1", "RoleBinding", target, coreapi.ApplicationInstaller)
	if err != nil {
		return err
	}
	installer, err := boundaryObject(ctx, live, "v1", "ServiceAccount", coreapi.DefaultWorkloads, target)
	if err != nil {
		return err
	}
	anchor := binding
	if anchor == nil {
		anchor = installer
	}
	if anchor != nil {
		old := anchor.GetLabels()[coreapi.ApplicationUIDLabel]
		if strings.HasPrefix(target, coreapi.ApplicationPrefix) != (old != "") || old != "" && !coreapi.UUID(old) {
			return errors.New("invalid installer identity")
		}
		if old != uid {
			active = false
			uid = old
		}
	} else if !active {
		return nil
	}
	// Helm can still need its installer to finish an uninstall. A release
	// already present without a verified grant must not acquire it by accident.
	if used && !active {
		return nil
	}
	if used && anchor == nil {
		return errors.New("cannot establish installer ownership under a running release")
	}

	objects := flux.WorkloadAccess(instance, target, uid)
	desired := make([]*unstructured.Unstructured, len(objects))
	current := make([]*unstructured.Unstructured, len(objects))
	// Verify every existing object, including the installer subject, before
	// making any changes. Never adopt a foreign identity by matching its name.
	for i, o := range objects {
		raw, err := json.Marshal(o)
		if err != nil {
			return err
		}
		want := &unstructured.Unstructured{}
		if err := json.Unmarshal(raw, want); err != nil {
			return err
		}
		desired[i] = want
		var got *unstructured.Unstructured
		switch {
		case o.Kind == "RoleBinding":
			got = binding
		case o.Metadata.Namespace == coreapi.DefaultWorkloads:
			got = installer
		default:
			got, err = boundaryObject(ctx, live, o.APIVersion, o.Kind, o.Metadata.Namespace, o.Metadata.Name)
			if err != nil {
				return err
			}
		}
		if got == nil {
			continue
		}
		if !matchesBoundary(want, got) {
			return fmt.Errorf("unverified %s/%s", o.Kind, o.Metadata.Name)
		}
		current[i] = got
	}
	if !active {
		// Keep the namespace and data. Withdraw in reverse dependency order.
		for i := len(current) - 1; i > 0; i-- {
			got := current[i]
			if got == nil {
				continue
			}
			id, rv := got.GetUID(), got.GetResourceVersion()
			if err := api.Delete(ctx, got, client.Preconditions{UID: &id, ResourceVersion: &rv}); err != nil {
				return err
			}
		}
		return nil
	}
	for i, want := range desired {
		if current[i] != nil {
			continue
		}
		got := want.DeepCopy()
		if err := api.Create(ctx, got); err != nil {
			return err
		}
		if !matchesBoundary(want, got) {
			return fmt.Errorf("unverified new %s/%s", want.GetKind(), want.GetName())
		}
	}
	return nil
}

func boundaryObject(ctx context.Context, live client.Reader, version, kind, ns, name string) (*unstructured.Unstructured, error) {
	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion(version)
	obj.SetKind(kind)
	if err := live.Get(ctx, client.ObjectKey{Namespace: ns, Name: name}, obj); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	return obj, nil
}

func matchesBoundary(want, got *unstructured.Unstructured) bool {
	if got.GetUID() == "" || got.GetResourceVersion() == "" || got.GetDeletionTimestamp() != nil || len(got.GetOwnerReferences()) != 0 || len(got.GetFinalizers()) != 0 || client.ObjectKeyFromObject(want) != client.ObjectKeyFromObject(got) {
		return false
	}
	labels := got.GetLabels()
	if want.GetKind() == "Namespace" && labels[core.LabelMetadataName] == want.GetName() {
		delete(labels, core.LabelMetadataName)
	}
	if !maps.Equal(labels, want.GetLabels()) {
		return false
	}
	switch want.GetKind() {
	case "Namespace":
		return true
	case "ServiceAccount":
		return got.Object["automountServiceAccountToken"] == false && got.Object["imagePullSecrets"] == nil && got.Object["secrets"] == nil
	case "RoleBinding":
		return reflect.DeepEqual(want.Object["roleRef"], got.Object["roleRef"]) && reflect.DeepEqual(want.Object["subjects"], got.Object["subjects"])
	}
	return false
}
