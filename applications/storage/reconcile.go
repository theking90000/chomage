package main

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"reflect"
	"slices"

	"github.com/theking90000/chomage/applications/storage/config"
	"github.com/theking90000/chomage/base"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	quantity "k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

var pending = base.Result{State: base.Pending}

func allocation(o *object) (config.Allocation, error) {
	spec, _ := o.Object["spec"].(fields)
	return config.Parse(o.GetName(), spec)
}

func (c reconciler) get(ctx context.Context, r resource, name string) (*object, error) {
	o, err := c.api(r).Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	return o, err
}

func (c reconciler) hold(ctx context.Context, r resource, o *object, key string, add bool) error {
	fs := slices.DeleteFunc(slices.Clone(o.GetFinalizers()), func(f string) bool { return f == key })
	if add {
		fs = append(fs, key)
	}
	patch, _ := json.Marshal(fields{"metadata": fields{"uid": string(o.GetUID()), "resourceVersion": o.GetResourceVersion(), "finalizers": fs}})
	_, err := c.api(r).Patch(ctx, o.GetName(), types.MergePatchType, patch, meta.PatchOptions{})
	return err
}

func (c reconciler) remove(ctx context.Context, r resource, o *object) error {
	uid, rv := o.GetUID(), o.GetResourceVersion()
	opts := meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}}
	if r == jobs {
		opts.PropagationPolicy = new(meta.DeletePropagationForeground)
	}
	return c.api(r).Delete(ctx, o.GetName(), opts)
}

func (c reconciler) sync(ctx context.Context, o *object, items []object) (base.Result, error) {
	if o.GetDeletionTimestamp() != nil && !slices.Contains(o.GetFinalizers(), finalizer) {
		return base.Result{State: base.Converged}, nil
	}
	status, _, _ := u.NestedMap(o.Object, "status")
	if status == nil {
		status = fields{}
	}
	result, err := c.reconcile(ctx, o, items, status)
	if err == nil || apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err) {
		return result, err
	}
	// A failed observation must never leave the last Ready=True visible.
	current, _, _ := u.NestedMap(o.Object, "status")
	if current == nil {
		current = fields{}
	}
	result, writeErr := c.report(ctx, o, current, "ObservationFailed", err.Error())
	return result, errors.Join(err, writeErr)
}

func (c reconciler) reconcile(ctx context.Context, o *object, items []object, status fields) (base.Result, error) {
	report := func(reason, msg string) (base.Result, error) { return c.report(ctx, o, status, reason, msg) }
	a, err := allocation(o)
	if err != nil {
		return report("InvalidSpec", err.Error())
	}
	if o.GetUID() == "" {
		return report("InvalidSpec", "Missing LocalStorage UID.")
	}
	if o.GetDeletionTimestamp() != nil {
		return c.withdraw(ctx, o, a, status)
	}
	for i := range items {
		other := &items[i]
		if other.GetUID() == o.GetUID() {
			continue
		}
		b, err := allocation(other)
		if err != nil {
			continue
		}
		if a.Volume == b.Volume {
			return report("VolumeConflict", "PV name also requested by "+other.GetName())
		}
		if a.Pool == b.Pool && config.Overlap(a.Path, b.Path) {
			return report("PathConflict", "Directory overlaps LocalStorage/"+other.GetName())
		}
	}
	pool, err := c.get(ctx, pools, a.Pool)
	if err != nil {
		return base.Result{}, err
	}
	if pool == nil {
		return report("PoolNotFound", "Missing StoragePool/"+a.Pool)
	}
	if ro, _, _ := u.NestedBool(pool.Object, "spec", "readOnly"); ro {
		return report("PoolReadOnly", "Select a writable pool.")
	}
	ready := condition(pool, "Ready")
	if pool.GetDeletionTimestamp() != nil || ready["lastTransitionTime"] == nil || ready["status"] != "True" || ready["observedGeneration"] != pool.GetGeneration() {
		return report("PoolNotReady", "Waiting for a current, ready StoragePool.")
	}
	root := field(pool, "status", "mountPath")
	machine := field(pool, "spec", "machine")
	fs := field(pool, "status", "filesystemUUID")
	hardware := field(pool, "status", "hardwareUUID")
	if pool.GetUID() == "" || machine == "" || root != "/var/mnt/"+a.Pool || fs == "" || hardware == "" {
		return report("PoolNotReady", "Pool identity or mount path is missing or invalid.")
	}
	node, err := c.get(ctx, nodes, machine)
	if err != nil {
		return base.Result{}, err
	}
	if node == nil || node.GetDeletionTimestamp() != nil || node.GetUID() == "" {
		return report("PoolNotReady", "Waiting for Node/"+machine)
	}
	hostname := node.GetLabels()["kubernetes.io/hostname"]
	if hostname == "" {
		return report("PoolNotReady", "Node lacks kubernetes.io/hostname.")
	}
	matchesNode, err := c.api(nodes).List(ctx, meta.ListOptions{LabelSelector: "kubernetes.io/hostname=" + hostname})
	if err != nil {
		return base.Result{}, err
	}
	if len(matchesNode.Items) != 1 || matchesNode.Items[0].GetUID() != node.GetUID() {
		return report("PoolNotReady", "Expected a unique hostname label for the selected Node.")
	}
	identity := fields{
		"machine": machine, "hostname": hostname,
		"mountPath": path.Join(root, a.Path), "persistentVolume": a.Volume,
		"poolUID": string(pool.GetUID()), "nodeUID": string(node.GetUID()),
		"hardwareUUID": hardware, "filesystemUUID": fs,
	}
	for k, v := range identity {
		if status["poolUID"] != nil && status[k] != v {
			return report("IdentityMismatch", "Storage identity changed. Check the original pool, filesystem and node.")
		}
	}
	size, err := quantity.ParseQuantity(field(pool, "status", "capacity"))
	if err != nil || size.Sign() <= 0 {
		return report("PoolNotReady", "Waiting for pool capacity.")
	}
	capacity := a.Capacity
	if pinned, ok := status["capacity"].(string); ok {
		capacity = pinned
	}
	if capacity == "" {
		capacity = size.String()
	}
	q, err := quantity.ParseQuantity(capacity)
	if err != nil || q.Sign() <= 0 || q.Cmp(size) > 0 {
		return report("InvalidCapacity", "Requested capacity exceeds the pool or is invalid.")
	}
	pv, err := c.get(ctx, volumes, a.Volume)
	if err != nil {
		return base.Result{}, err
	}
	if pv != nil && (pv.GetAnnotations()[owner] != string(o.GetUID()) || status["poolUID"] == nil) {
		return report("VolumeConflict", "PV already exists outside this allocation.")
	}
	// Install the local finalizer before acquiring any external holds.
	if !slices.Contains(o.GetFinalizers(), finalizer) {
		return pending, c.hold(ctx, locals, o, finalizer, true)
	}
	if status["poolUID"] == nil {
		for k, v := range identity {
			status[k] = v
		}
		status["capacity"] = q.String()
		return report("DirectoryPending", "Recorded storage identity and capacity.")
	}
	key := consumer(o)
	if !slices.Contains(pool.GetFinalizers(), key) {
		return pending, c.hold(ctx, pools, pool, key, true)
	}
	return c.provision(ctx, o, pool, a, pv, status)
}

// Only publish a PV after the Job for this particular mount has succeeded.
func (c reconciler) provision(ctx context.Context, o, pool *object, a config.Allocation, pv *object, status fields) (base.Result, error) {
	report := func(reason, msg string) (base.Result, error) { return c.report(ctx, o, status, reason, msg) }
	rev, _ := condition(pool, "Ready")["lastTransitionTime"].(string)
	desired := volume(o, status)
	if pv != nil {
		if pv.GetDeletionTimestamp() != nil || !matches(pv, desired, status) {
			return report("VolumeConflict", "Managed PV identity or configuration changed.")
		}
		status["volumeUID"] = string(pv.GetUID())
		if field(pv, "status", "phase") == "Released" {
			status["released"] = true
			return report("Released", "PV retained. Reclaim it explicitly before reuse.")
		}
		if field(pv, "status", "phase") == "Failed" {
			return report("VolumeConflict", "Kubernetes reports a failed PV.")
		}
		status["claimed"] = field(pv, "spec", "claimRef", "name") != "" || field(pv, "status", "phase") == "Bound"
		delete(status, "released")
	} else if status["released"] == true || status["claimed"] == true {
		return report("VolumeConflict", "Previously claimed PV is missing. Review retained data before reusing this path.")
	}
	job, err := c.get(ctx, jobs, jobName(o))
	if err != nil {
		return base.Result{}, err
	}
	if job != nil && !ownedJob(job, o) {
		return report("DirectoryFailed", "Job name is already in use.")
	}
	if job != nil && job.GetDeletionTimestamp() != nil {
		return report("DirectoryPending", "Waiting for directory Job cleanup.")
	}
	// A new pool mount or missing PV invalidates old preparation evidence.
	if job != nil && (job.GetAnnotations()[mountRevision] != rev || pv == nil && status["volumeUID"] != nil) {
		if err := c.remove(ctx, jobs, job); err != nil {
			return base.Result{}, err
		}
		return pending, nil
	}
	if job == nil {
		if pv == nil && status["volumeUID"] != nil {
			delete(status, "volumeUID")
			return report("DirectoryPending", "Verifying the directory before recreating the PV.")
		}
		if err := c.checkCurrent(ctx, o, pool, status); err != nil {
			return base.Result{}, err
		}
		root := field(pool, "status", "mountPath")
		machine := field(pool, "spec", "machine")
		fs := field(pool, "status", "filesystemUUID")
		_, err = c.api(jobs).Create(ctx, c.job(o, a, root, machine, fs, rev), meta.CreateOptions{})
		if err != nil {
			return base.Result{}, err
		}
		return report("DirectoryPending", "Started directory preparation.")
	}
	if condition(job, "Failed")["status"] == "True" {
		return report("DirectoryFailed", "Inspect Job/"+job.GetName()+" and delete the failed Job to retry.")
	}
	if condition(job, "Complete")["status"] != "True" {
		return report("DirectoryPending", "Waiting for the directory worker.")
	}
	if pv == nil {
		if err := c.checkCurrent(ctx, o, pool, status); err != nil {
			return base.Result{}, err
		}
		_, err = c.api(volumes).Create(ctx, desired, meta.CreateOptions{})
		return pending, err
	}
	return report("Provisioned", "Directory and persistent volume verified.")
}

func consumer(o *object) string { return "storage.chomage.dev/consumer-" + string(o.GetUID()) }

func (c reconciler) checkCurrent(ctx context.Context, o, pool *object, status fields) error {
	node, err := c.get(ctx, nodes, field(pool, "spec", "machine"))
	if err != nil {
		return err
	}
	if node == nil || node.GetDeletionTimestamp() != nil || string(node.GetUID()) != status["nodeUID"] || node.GetLabels()["kubernetes.io/hostname"] != status["hostname"] {
		return errors.New("node changed during reconciliation")
	}
	for r, old := range map[resource]*object{locals: o, pools: pool} {
		live, err := c.get(ctx, r, old.GetName())
		if err != nil {
			return err
		}
		if live == nil || live.GetDeletionTimestamp() != nil || live.GetResourceVersion() != old.GetResourceVersion() || live.GetUID() != old.GetUID() {
			return errors.New("allocation or pool changed during reconciliation")
		}
	}
	return nil
}

func volume(o *object, s fields) *object {
	return &object{Object: fields{
		"apiVersion": "v1", "kind": "PersistentVolume",
		"metadata": fields{"name": s["persistentVolume"], "annotations": fields{owner: string(o.GetUID())}},
		"spec": fields{
			"capacity": fields{"storage": s["capacity"]}, "volumeMode": "Filesystem", "accessModes": []any{"ReadWriteOnce"},
			"persistentVolumeReclaimPolicy": "Retain", "storageClassName": "",
			"local": fields{"path": s["mountPath"]},
			"nodeAffinity": fields{"required": fields{"nodeSelectorTerms": []any{fields{
				"matchExpressions": []any{fields{"key": "kubernetes.io/hostname", "operator": "In", "values": []any{s["hostname"]}}},
			}}}},
		},
	}}
}

func matches(pv, desired *object, s fields) bool {
	if id, ok := s["volumeUID"].(string); ok && id != string(pv.GetUID()) {
		return false
	}
	got, _, _ := u.NestedMap(pv.Object, "spec")
	delete(got, "claimRef")
	if got["storageClassName"] == nil {
		got["storageClassName"] = ""
	}
	return reflect.DeepEqual(got, desired.Object["spec"])
}

func (c reconciler) withdraw(ctx context.Context, o *object, a config.Allocation, s fields) (base.Result, error) {
	block := func(reason, msg string) (base.Result, error) { return c.report(ctx, o, s, reason, msg) }
	pv, err := c.get(ctx, volumes, a.Volume)
	if err != nil {
		return base.Result{}, err
	}
	if pv != nil && (pv.GetAnnotations()[owner] == string(o.GetUID()) || s["volumeUID"] != nil) {
		if pv.GetAnnotations()[owner] != string(o.GetUID()) || s["poolUID"] == nil || !matches(pv, volume(o, s), s) {
			return block("VolumeConflict", "Refusing to delete a changed PV.")
		}
		phase := field(pv, "status", "phase")
		if phase == "Bound" || phase != "Released" && field(pv, "spec", "claimRef", "name") != "" {
			return block("VolumeBound", "Remove the consuming PVC before withdrawing storage.")
		}
		if pv.GetDeletionTimestamp() != nil {
			return block("Deleting", "Waiting for PV deletion.")
		}
		return pending, c.remove(ctx, volumes, pv)
	}
	job, err := c.get(ctx, jobs, jobName(o))
	if err != nil {
		return base.Result{}, err
	}
	if job != nil && ownedJob(job, o) {
		if job.GetDeletionTimestamp() != nil {
			return block("Deleting", "Waiting for Job deletion.")
		}
		return pending, c.remove(ctx, jobs, job)
	}
	pool, err := c.get(ctx, pools, a.Pool)
	if err != nil {
		return base.Result{}, err
	}
	if pool != nil && slices.Contains(pool.GetFinalizers(), consumer(o)) {
		if s["poolUID"] != string(pool.GetUID()) {
			return block("IdentityMismatch", "Refusing to release a different pool.")
		}
		return pending, c.hold(ctx, pools, pool, consumer(o), false)
	}
	return pending, c.hold(ctx, locals, o, finalizer, false)
}
