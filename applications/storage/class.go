package main

import (
	"context"
	"errors"
	"path"
	"reflect"
	"time"

	"github.com/theking90000/chomage/applications/storage/config"
	"github.com/theking90000/chomage/base"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// StoragePool owns mount verification. Both class generation and provisioning
// use the same public readiness and scheduling constraints.
type target struct {
	pool, node          *object
	root, machine, host string
}

func (c reconciler) resolve(ctx context.Context, name string) (target, string, error) {
	p, err := c.get(ctx, pools, name)
	if err != nil {
		return target{}, "", err
	}
	if p == nil || p.GetDeletionTimestamp() != nil || p.GetUID() == "" {
		return target{}, "Missing or deleting pool " + name, nil
	}
	ready := condition(p, "Ready")
	ro, _, _ := u.NestedBool(p.Object, "spec", "readOnly")
	t := target{pool: p, root: field(p, "status", "mountPath"), machine: field(p, "spec", "machine")}
	if ro || ready["status"] != "True" || ready["observedGeneration"] != p.GetGeneration() || !path.IsAbs(t.root) || t.root == "/" || path.Clean(t.root) != t.root || t.machine == "" {
		return t, "Waiting for a ready writable pool " + name, nil
	}
	node, err := c.get(ctx, nodes, t.machine)
	if err != nil {
		return t, "", err
	}
	if node == nil || node.GetDeletionTimestamp() != nil || node.GetLabels()[hostname] == "" {
		return t, "Missing node or hostname for " + t.machine, nil
	}
	t.node = node
	t.host = node.GetLabels()[hostname]
	matches, err := c.api(nodes).List(ctx, meta.ListOptions{LabelSelector: hostname + "=" + t.host})
	if err != nil {
		return t, "", err
	}
	if len(matches.Items) != 1 || matches.Items[0].GetUID() != node.GetUID() {
		return t, "Ambiguous node hostname " + t.host, nil
	}
	return t, "", nil
}

func (t target) policy(parent string) fields {
	params := fields{"pool": t.pool.GetName()}
	if parent != "" {
		params["basePath"] = parent
	}
	return fields{
		"provisioner": provisioner, "parameters": params, "reclaimPolicy": "Retain", "volumeBindingMode": "WaitForFirstConsumer",
		"allowedTopologies": []any{fields{"matchLabelExpressions": []any{fields{"key": hostname, "values": []any{t.host}}}}},
	}
}

func (t target) matches(sc *object, parent string) bool {
	if sc.GetDeletionTimestamp() != nil || parent != "" && !config.ValidPath(parent) {
		return false
	}
	for k, v := range t.policy(parent) {
		if !reflect.DeepEqual(sc.Object[k], v) {
			return false
		}
	}
	return true
}

func (c reconciler) syncClass(ctx context.Context, o *object) (base.Result, error) {
	failed := func(err error) (base.Result, error) {
		r, e := c.report(ctx, o, "ObservationFailed", err.Error())
		return r, errors.Join(err, e)
	}
	t, msg, err := c.resolve(ctx, field(o, "spec", "pool"))
	if err != nil {
		return failed(err)
	}
	if msg != "" {
		return c.report(ctx, o, "PoolNotReady", msg)
	}
	parent := field(o, "spec", "basePath")
	if parent != "" && !config.ValidPath(parent) {
		return c.report(ctx, o, "InvalidSpec", "Invalid relative basePath.")
	}
	sc, err := c.get(ctx, classes, o.GetName())
	if err != nil {
		return failed(err)
	}
	if sc == nil {
		desired := &object{Object: t.policy(parent)}
		desired.SetAPIVersion("storage.k8s.io/v1")
		desired.SetKind("StorageClass")
		desired.SetName(o.GetName())
		desired.SetOwnerReferences([]meta.OwnerReference{{APIVersion: o.GetAPIVersion(), Kind: o.GetKind(), Name: o.GetName(), UID: o.GetUID(), Controller: new(true)}})
		_, err = c.api(classes).Create(ctx, desired, meta.CreateOptions{})
		if err != nil {
			return failed(err)
		}
		return pending, nil
	}
	if !meta.IsControlledBy(sc, o) || !t.matches(sc, parent) {
		return c.report(ctx, o, "ClassConflict", "Check ownership, parameters and topology of StorageClass/"+o.GetName())
	}
	return c.report(ctx, o, "Ready", "StorageClass matches the pool.")
}

func (c reconciler) report(ctx context.Context, o *object, reason, message string) (base.Result, error) {
	ready, state := "False", base.Blocked
	switch reason {
	case "Ready":
		ready, state = "True", base.Converged
	case "ObservationFailed":
		ready, state = "Unknown", base.Unknown
	}
	old := condition(o, "Ready")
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
	_, err := c.api(locals).UpdateStatus(ctx, o, meta.UpdateOptions{})
	return base.Result{State: base.Pending}, err
}
