package main

import (
	"context"
	"fmt"
	"reflect"
	"time"

	"github.com/theking90000/chomage/applications/remote-storage/config"
	"github.com/theking90000/chomage/base"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const annotation = "credentials.chomage.dev/configData"
const driver = "rclone.csi.veloxpack.io"

func owner(o *object) []meta.OwnerReference {
	return []meta.OwnerReference{{APIVersion: o.GetAPIVersion(), Kind: o.GetKind(), Name: o.GetName(), UID: o.GetUID(), Controller: new(true)}}
}

func secretName(o *object) string { return "rclone-" + string(o.GetUID()) }

// Only the Credential reconciler writes configData. Keep its name stable across rotations.
func (c reconciler) syncRemote(ctx context.Context, o *object) (base.Result, error) {
	ref := field(o, "spec", "credentialRef", "name")
	if ref == "" || !config.ValidRemote(field(o, "spec", "remote")) {
		return c.report(ctx, remotes, o, "InvalidSpec", "Check the Credential reference and remote section.")
	}
	api := c.client.Resource(secrets).Namespace(c.namespace)
	s, err := api.Get(ctx, secretName(o), meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		s = &object{}
		s.SetKind("Secret")
		s.SetAPIVersion("v1")
		s.SetName(secretName(o))
		s.SetNamespace(c.namespace)
		s.SetAnnotations(map[string]string{annotation: ref})
		s.SetOwnerReferences(owner(o))
		_, err = api.Create(ctx, s, meta.CreateOptions{})
		if err == nil {
			return base.Result{State: base.Pending}, nil
		}
	}
	if err != nil {
		return base.Result{}, fmt.Errorf("credential request: %s", apierrors.ReasonForError(err))
	}
	if !meta.IsControlledBy(s, o) || s.GetDeletionTimestamp() != nil || s.GetAnnotations()[annotation] != ref {
		return c.report(ctx, remotes, o, "CredentialConflict", "Check the Secret owner and credential annotation.")
	}
	if field(s, "data", "configData") == "" {
		return c.report(ctx, remotes, o, "WaitingForCredential", "Waiting for configData from Credential/"+ref)
	}
	return c.report(ctx, remotes, o, "Ready", "The CSI configuration has been delivered.")
}

func (c reconciler) policy(o, remote *object) fields {
	path := field(o, "spec", "basePath")
	if field(o, "spec", "pathPolicy") == "PerClaim" {
		// External provisioner supplies the generated PV name via --extra-create-metadata.
		path += "/${pv.metadata.name}"
	}
	// FUSE runs as root in the plugin. Consumers can run under other UIDs.
	params := fields{
		"allow-other": "true",
		"remote":      field(remote, "spec", "remote"),
		"remotePath":  path,
		"csi.storage.k8s.io/node-publish-secret-name":      secretName(remote),
		"csi.storage.k8s.io/node-publish-secret-namespace": c.namespace,
	}
	if mode := field(o, "spec", "cacheMode"); mode != "" {
		params["vfs-cache-mode"] = mode
	}
	return fields{"provisioner": driver, "parameters": params, "reclaimPolicy": "Retain", "volumeBindingMode": "Immediate"}
}

func (c reconciler) syncClass(ctx context.Context, o *object) (base.Result, error) {
	name := field(o, "spec", "remoteRef", "name")
	if name == "" || !config.ValidClass(field(o, "spec", "basePath"), field(o, "spec", "pathPolicy"), field(o, "spec", "cacheMode")) {
		return c.report(ctx, offers, o, "InvalidSpec", "Check remoteRef, basePath, pathPolicy and cacheMode.")
	}
	remote, err := c.client.Resource(remotes).Get(ctx, name, meta.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return base.Result{}, err
	}
	if err != nil || remote.GetDeletionTimestamp() != nil || !ready(remote) {
		return c.report(ctx, offers, o, "RemoteNotReady", "Waiting for RcloneRemote/"+name)
	}
	api := c.client.Resource(classes)
	sc, err := api.Get(ctx, o.GetName(), meta.GetOptions{})
	policy := c.policy(o, remote)
	if apierrors.IsNotFound(err) {
		desired := &object{Object: policy}
		desired.SetKind("StorageClass")
		desired.SetAPIVersion("storage.k8s.io/v1")
		desired.SetName(o.GetName())
		desired.SetOwnerReferences(owner(o))
		_, err = api.Create(ctx, desired, meta.CreateOptions{})
		return base.Result{State: base.Pending}, err
	}
	if err != nil {
		return base.Result{}, err
	}
	matches := meta.IsControlledBy(sc, o) && sc.GetDeletionTimestamp() == nil
	for key, value := range policy {
		matches = matches && reflect.DeepEqual(sc.Object[key], value)
	}
	if !matches {
		return c.report(ctx, offers, o, "ClassConflict", "Check the owner and parameters of StorageClass/"+o.GetName())
	}
	return c.report(ctx, offers, o, "Ready", "StorageClass matches the remote policy.")
}

func condition(o *object) fields {
	cs, _, _ := u.NestedSlice(o.Object, "status", "conditions")
	for _, entry := range cs {
		if m, ok := entry.(fields); ok && m["type"] == "Ready" {
			return m
		}
	}
	return nil
}

func ready(o *object) bool {
	cond := condition(o)
	return cond["status"] == "True" && cond["observedGeneration"] == o.GetGeneration()
}

func (c reconciler) report(ctx context.Context, kind resource, o *object, reason, message string) (base.Result, error) {
	ready, state := "False", base.Blocked
	switch reason {
	case "Ready":
		ready, state = "True", base.Converged
	case "ObservationFailed":
		ready, state = "Unknown", base.Unknown
	}
	old := condition(o)
	transition := old["lastTransitionTime"]
	if old["status"] != ready || transition == nil {
		transition = time.Now().UTC().Format(time.RFC3339)
	}
	status := fields{"conditions": []any{fields{"type": "Ready", "status": ready, "reason": reason, "message": message, "observedGeneration": o.GetGeneration(), "lastTransitionTime": transition}}}
	if reflect.DeepEqual(o.Object["status"], status) {
		if state == base.Converged {
			return base.Result{State: state}, nil
		}
		return base.Result{State: state, Message: message}, nil
	}
	o.Object["status"] = status
	_, err := c.client.Resource(kind).UpdateStatus(ctx, o, meta.UpdateOptions{})
	return base.Result{State: base.Pending}, err
}
