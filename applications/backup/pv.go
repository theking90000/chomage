package main

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/theking90000/chomage/base"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

var pvs = schema.GroupVersionResource{Version: "v1", Resource: "persistentvolumes"}

const cleanupFinalizer = "backup.chomage.dev/temporary-claim"
const pvAnnotation = "backup.chomage.dev/volume-uid"

func hasCleanup(o *object) bool { return slices.Contains(o.GetFinalizers(), cleanupFinalizer) }
func tempName(o *object) string { return "backup-" + string(o.GetUID()) }

func (c reconciler) finalizer(ctx context.Context, o *object, add bool) error {
	fs := slices.DeleteFunc(slices.Clone(o.GetFinalizers()), func(f string) bool { return f == cleanupFinalizer })
	if add {
		fs = append(fs, cleanupFinalizer)
	}
	patch, _ := json.Marshal(fields{"metadata": fields{"uid": string(o.GetUID()), "resourceVersion": o.GetResourceVersion(), "finalizers": fs}})
	_, err := c.api(backups).Patch(ctx, o.GetName(), types.MergePatchType, patch, meta.PatchOptions{})
	return err
}

// Resolve both sides of the binding. An existing PVC is borrowed, never owned.
func (c reconciler) pvSource(ctx context.Context, o *object) (string, fields, error) {
	name := field(o, "spec", "source")
	pv, err := c.client.Resource(pvs).Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "", status("Failed", "PVNotFound"), nil
	}
	if err != nil {
		return "", nil, err
	}
	if pv.GetDeletionTimestamp() != nil || field(pv, "spec", "volumeMode") == "Block" {
		return "", status("Failed", "PVUnavailable"), nil
	}
	phase := field(pv, "status", "phase")
	if phase == "Released" || phase == "Failed" {
		return "", status("Failed", "PV"+phase), nil
	}
	if phase == "Bound" {
		claimName := field(pv, "spec", "claimRef", "name")
		if field(pv, "spec", "claimRef", "namespace") != c.namespace {
			return "", status("Failed", "ClaimNamespaceMismatch"), nil
		}
		pvc, err := c.api(volumes).Get(ctx, claimName, meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			return "", status("Failed", "StaleBinding"), nil
		}
		if err != nil {
			return "", nil, err
		}
		if pvc.GetDeletionTimestamp() != nil || field(pvc, "status", "phase") == "Lost" || string(pvc.GetUID()) != field(pv, "spec", "claimRef", "uid") || field(pvc, "spec", "volumeName") != name {
			return "", status("Failed", "StaleBinding"), nil
		}
		if meta.IsControlledBy(pvc, o) {
			if !hasCleanup(o) || pvc.GetAnnotations()[pvAnnotation] != string(pv.GetUID()) || claimName != tempName(o) {
				return "", status("Failed", "ClaimConflict"), nil
			}
			if state := recordClaim(o, pvc); state != nil {
				return "", state, nil
			}
		} else if pvc.GetAnnotations()[pvAnnotation] != "" || hasCleanup(o) {
			return "", status("Failed", "ClaimConflict"), nil
		}
		if field(pvc, "status", "phase") != "Bound" {
			return "", status("Pending", "Binding"), nil
		}
		return claimName, nil, nil
	}
	if phase != "Available" {
		return "", status("Failed", "PVUnavailable"), nil
	}
	if field(pv, "spec", "persistentVolumeReclaimPolicy") != "Retain" {
		return "", status("Failed", "UnsafeReclaimPolicy"), nil
	}
	if field(pv, "spec", "claimRef", "name") != "" {
		if hasCleanup(o) && field(pv, "spec", "claimRef", "name") == tempName(o) && field(pv, "spec", "claimRef", "namespace") == c.namespace {
			return "", status("Pending", "Binding"), nil
		}
		return "", status("Failed", "PVReserved"), nil
	}
	if !hasCleanup(o) {
		return "", nil, c.finalizer(ctx, o, true)
	}
	state, err := c.requestClaim(ctx, o, pv)
	return "", state, err
}

func recordClaim(o, pvc *object) fields {
	uid := field(o, "status", "temporaryClaimUID")
	if uid == "" {
		return fields{"phase": "Pending", "reason": "Binding", "temporaryClaimUID": string(pvc.GetUID()), "volumeUID": pvc.GetAnnotations()[pvAnnotation]}
	}
	if uid != string(pvc.GetUID()) || field(o, "status", "volumeUID") != pvc.GetAnnotations()[pvAnnotation] {
		return status("Failed", "ClaimConflict")
	}
	return nil
}

func (c reconciler) requestClaim(ctx context.Context, o, pv *object) (fields, error) {
	name := tempName(o)
	pvc, err := c.api(volumes).Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		if field(o, "status", "temporaryClaimUID") != "" {
			return status("Failed", "ClaimLost"), nil
		}
		modes, _, _ := u.NestedSlice(pv.Object, "spec", "accessModes")
		pvc = &object{Object: fields{"apiVersion": "v1", "kind": "PersistentVolumeClaim", "spec": fields{
			"volumeName": pv.GetName(), "storageClassName": field(pv, "spec", "storageClassName"),
			"accessModes": modes, "volumeMode": "Filesystem",
			"resources": fields{"requests": fields{"storage": field(pv, "spec", "capacity", "storage")}},
		}}}
		pvc.SetNamespace(c.namespace)
		pvc.SetName(name)
		pvc.SetAnnotations(map[string]string{pvAnnotation: string(pv.GetUID())})
		pvc.SetOwnerReferences([]meta.OwnerReference{owner(o)})
		pvc, err = c.api(volumes).Create(ctx, pvc, meta.CreateOptions{})
		if err != nil {
			return status("Failed", "ClaimCreationFailed"+string(apierrors.ReasonForError(err))), nil
		}
	}
	if err != nil {
		return nil, err
	}
	if !meta.IsControlledBy(pvc, o) || pvc.GetAnnotations()[pvAnnotation] != string(pv.GetUID()) || field(pvc, "spec", "volumeName") != pv.GetName() {
		return status("Failed", "ClaimConflict"), nil
	}
	if state := recordClaim(o, pvc); state != nil {
		return state, nil
	}
	return status("Pending", "Binding"), nil
}

// Keep the terminal report across cleanup retries. The PVC UID must be
// durable before deletion so a restart can identify the released binding.
func (c reconciler) cleanup(ctx context.Context, o *object, s fields) (base.Result, error) {
	if s == nil {
		s = fields{}
	}
	pending := base.Result{State: base.Pending}
	save := func(reason string) (base.Result, error) {
		if s["cleanup"] == reason {
			return base.Result{State: base.Blocked, Message: reason}, nil
		}
		s["cleanup"] = reason
		o.Object["status"] = s
		_, err := c.api(backups).UpdateStatus(ctx, o, meta.UpdateOptions{})
		return pending, err
	}
	finish := func() (base.Result, error) {
		if s["cleanup"] != "Complete" {
			return save("Complete")
		}
		return pending, c.finalizer(ctx, o, false)
	}
	name := tempName(o)
	done, err := c.removeWorker(ctx, o, name)
	if err != nil {
		return base.Result{}, err
	}
	if !done {
		return save("WaitingForWorkerDeletion")
	}
	pvc, err := c.api(volumes).Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		pvc = nil
	} else if err != nil {
		return base.Result{}, err
	}
	if pvc != nil && !meta.IsControlledBy(pvc, o) {
		if s["temporaryClaimUID"] == string(pvc.GetUID()) {
			return save("ClaimConflict")
		}
		pvc = nil
	}
	if pvc == nil && s["temporaryClaimUID"] == nil {
		return finish()
	}
	pv, err := c.client.Resource(pvs).Get(ctx, field(o, "spec", "source"), meta.GetOptions{})
	if apierrors.IsNotFound(err) && pvc == nil {
		return finish()
	}
	if err != nil {
		return base.Result{}, err
	}
	if pvc != nil {
		if field(pvc, "spec", "volumeName") != pv.GetName() || pvc.GetAnnotations()[pvAnnotation] != string(pv.GetUID()) {
			return save("ClaimConflict")
		}
		if s["temporaryClaimUID"] == nil {
			s["temporaryClaimUID"] = string(pvc.GetUID())
			s["volumeUID"] = string(pv.GetUID())
			return save("IdentifiedClaim")
		}
		if s["temporaryClaimUID"] != string(pvc.GetUID()) || s["volumeUID"] != string(pv.GetUID()) {
			return save("ClaimConflict")
		}
		if field(pv, "spec", "persistentVolumeReclaimPolicy") != "Retain" {
			return save("UnsafeReclaimPolicy")
		}
		if pvc.GetDeletionTimestamp() != nil {
			return save("WaitingForClaimDeletion")
		}
		uid, rv := pvc.GetUID(), pvc.GetResourceVersion()
		err = c.api(volumes).Delete(ctx, name, meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}})
		return pending, err
	}
	// Retain leaves the old claimRef behind. Only undo our precise binding.
	if string(pv.GetUID()) != s["volumeUID"] ||
		field(pv, "spec", "claimRef", "uid") != s["temporaryClaimUID"] ||
		field(pv, "spec", "claimRef", "namespace") != c.namespace ||
		field(pv, "spec", "claimRef", "name") != name {
		return finish()
	}
	if field(pv, "spec", "persistentVolumeReclaimPolicy") != "Retain" {
		return save("UnsafeReclaimPolicy")
	}
	if field(pv, "status", "phase") != "Released" {
		return save("WaitingForRelease")
	}
	patch, _ := json.Marshal(fields{"metadata": fields{"uid": string(pv.GetUID()), "resourceVersion": pv.GetResourceVersion()}, "spec": fields{"claimRef": nil}})
	_, err = c.client.Resource(pvs).Patch(ctx, pv.GetName(), types.MergePatchType, patch, meta.PatchOptions{})
	return pending, err
}
