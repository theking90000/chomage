package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/theking90000/chomage/applications/remote-storage/config"
	"github.com/theking90000/chomage/base"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const annotation = "credentials.chomage.dev/configData"
const publishSecret = "csi.storage.k8s.io/node-publish-secret-name"
const driver = "rclone.csi.veloxpack.io"

func owner(o *object) []meta.OwnerReference {
	return []meta.OwnerReference{{APIVersion: o.GetAPIVersion(), Kind: o.GetKind(), Name: o.GetName(), UID: o.GetUID(), Controller: new(true)}}
}

func secretName(o *object) string { return "rclone-" + string(o.GetUID()) }

type observation struct {
	remote          *object
	sections        []string
	delivered       *[sha256.Size]byte
	reason, message string
	created         bool
}

// Read configuration before publishing any class. Veloxpack keys its global
// configuration by INI section name, not by Secret or RcloneRemote UID.
func (c reconciler) observe(ctx context.Context, o *object) (observation, error) {
	obs := observation{remote: o}
	ref := field(o, "spec", "credentialRef", "name")
	selected := field(o, "spec", "remote")
	if ref == "" || !config.ValidRemote(selected) {
		obs.reason, obs.message = "InvalidSpec", "Check the Credential reference and remote section."
		return obs, nil
	}
	obs.sections = []string{selected}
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
		obs.created = err == nil
	}
	if err != nil {
		return obs, fmt.Errorf("credential request: %s", apierrors.ReasonForError(err))
	}
	if !meta.IsControlledBy(s, o) || s.GetDeletionTimestamp() != nil || s.GetAnnotations()[annotation] != ref {
		obs.reason, obs.message = "CredentialConflict", "Check the Secret owner and credential annotation."
		return obs, nil
	}
	encoded := field(s, "data", "configData")
	if encoded == "" {
		obs.reason, obs.message = "WaitingForCredential", "Waiting for configData from Credential/"+ref
		return obs, nil
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	defer clear(data)
	if err == nil {
		sum := sha256.Sum256(data)
		obs.delivered = &sum
		all, selectable := config.Sections(data)
		obs.sections = all
		if slices.Contains(selectable, selected) {
			obs.reason, obs.message = "Ready", "The CSI configuration has been delivered."
			return obs, nil
		}
	}
	obs.reason, obs.message = "InvalidConfiguration", "Check the rclone configuration and selected section in Credential/"+ref
	return obs, nil
}

// The operator rotates one Secret at a time. Compare every delivered copy
// of a Credential, even if a rotation changes the set of section names.
// Never persist the digest or include it in diagnostics.
func markRotations(observations []observation) {
	first := map[string]*[sha256.Size]byte{}
	rotating := map[string]bool{}
	for _, obs := range observations {
		if obs.delivered == nil {
			continue
		}
		name := field(obs.remote, "spec", "credentialRef", "name")
		if prior := first[name]; prior != nil && *prior != *obs.delivered {
			rotating[name] = true
		}
		first[name] = obs.delivered
	}
	for i := range observations {
		obs := &observations[i]
		if obs.reason == "Ready" && rotating[field(obs.remote, "spec", "credentialRef", "name")] {
			obs.reason = "CredentialRotating"
			obs.message = "Waiting for all delivered copies of the Credential to match."
		}
	}
}

// A single file may back several remotes selecting different sections.
// Different files must have disjoint section names, even for nested remotes.
func markConflicts(observations []observation) {
	// Compare in resource order so the diagnostic stays stable across rounds.
	sections := map[string][]*observation{}
	conflict := func(a, b *observation) {
		if a.reason != "RemoteNameConflict" {
			a.reason = "RemoteNameConflict"
			a.message = "An rclone section conflicts with RcloneRemote/" + b.remote.GetName() + ". Use unique section names."
		}
	}
	for i := range observations {
		obs := &observations[i]
		for _, section := range obs.sections {
			for _, other := range sections[section] {
				sameFile := field(obs.remote, "spec", "credentialRef", "name") == field(other.remote, "spec", "credentialRef", "name")
				if sameFile && field(obs.remote, "spec", "remote") != field(other.remote, "spec", "remote") {
					continue
				}
				conflict(obs, other)
				conflict(other, obs)
			}
			sections[section] = append(sections[section], obs)
		}
	}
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
		publishSecret: secretName(remote),
		"csi.storage.k8s.io/node-publish-secret-namespace": c.namespace,
	}
	if mode := field(o, "spec", "cacheMode"); mode != "" {
		params["vfs-cache-mode"] = mode
	}
	return fields{"provisioner": driver, "parameters": params, "reclaimPolicy": "Retain", "volumeBindingMode": "Immediate"}
}

func (c reconciler) syncClass(ctx context.Context, o, remote *object, complete bool) (base.Result, error) {
	name := field(o, "spec", "remoteRef", "name")
	if name == "" || !config.ValidClass(field(o, "spec", "basePath"), field(o, "spec", "pathPolicy"), field(o, "spec", "cacheMode")) {
		return c.report(ctx, offers, o, "InvalidSpec", "Check remoteRef, basePath, pathPolicy and cacheMode.")
	}
	api := c.client.Resource(classes)
	sc, err := api.Get(ctx, o.GetName(), meta.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return base.Result{}, err
	}
	if err == nil {
		if !meta.IsControlledBy(sc, o) || field(sc, "provisioner") != driver {
			return c.report(ctx, offers, o, "ClassConflict", "Check ownership of StorageClass/"+o.GetName())
		}
		if sc.GetDeletionTimestamp() != nil {
			return c.report(ctx, offers, o, "Withdrawing", "Waiting for StorageClass removal.")
		}
		// A delete and recreation can happen between passes. The old class
		// still references the previous remote UID through its immutable Secret name.
		if remote == nil || field(sc, "parameters", publishSecret) != secretName(remote) {
			uid, rv := sc.GetUID(), sc.GetResourceVersion()
			err = api.Delete(ctx, sc.GetName(), meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}})
			if err != nil && !apierrors.IsNotFound(err) {
				return base.Result{}, err
			}
			_, err = c.report(ctx, offers, o, "RemoteNotReady", "Waiting for RcloneRemote/"+name)
			return base.Result{State: base.Pending}, err
		}
	}
	if remote == nil {
		return c.report(ctx, offers, o, "RemoteNotReady", "Waiting for RcloneRemote/"+name)
	}
	// Preserve a matching class on uncertain evidence. Withdrawals above
	// depend only on known absence, an invalid remote or a replaced UID.
	if !complete {
		return c.report(ctx, offers, o, "InventoryIncomplete", "Waiting for a complete configuration inventory.")
	}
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
	matches := true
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

func (c reconciler) report(ctx context.Context, kind resource, o *object, reason, message string) (base.Result, error) {
	ready, state := "False", base.Blocked
	switch reason {
	case "Ready":
		ready, state = "True", base.Converged
	case "ObservationFailed", "InventoryIncomplete":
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
