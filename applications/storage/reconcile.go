package main

import (
	"context"
	"encoding/json"
	"path"
	"reflect"
	"slices"
	"strings"

	"github.com/theking90000/chomage/applications/storage/config"
	"github.com/theking90000/chomage/base"
	poolpath "github.com/theking90000/chomage/packages/storagepool/reservation"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	quantity "k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

var (
	pending = base.Result{State: base.Pending}
	done    = base.Result{State: base.Converged}
)

func blocked(msg string) (base.Result, error) {
	return base.Result{State: base.Blocked, Message: msg}, nil
}

func (c reconciler) get(ctx context.Context, r resource, name string) (*object, error) {
	o, err := c.api(r).Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	return o, err
}

// A retained volume outlives its claim and class. A pool name alone
// cannot identify a replacement. Older PVs need a surviving pool link.
func usesPool(pv, p *object) bool {
	a := pv.GetAnnotations()
	id := a[owner]
	if id == "" || pv.GetName() != "pvc-"+id || a["pv.kubernetes.io/provisioned-by"] != provisioner {
		return false
	}
	if uid := a[poolUID]; uid != "" {
		return uid == string(p.GetUID())
	}
	return field(p, "metadata", "annotations", reservation+id) != "" || slices.Contains(p.GetFinalizers(), provisioner+"/consumer-"+id)
}

func (c reconciler) protect(ctx context.Context, p *object, pvs, workers map[string]*object) (base.Result, error) {
	annotations := p.GetAnnotations()
	// A PV takes over the worker's reservation at publication. Repair one
	// change per pass because each patch advances the pool resource version.
	for name, job := range workers {
		if !strings.HasPrefix(name, "pvc-") || !meta.IsControlledBy(job, p) {
			continue
		}
		if pv := pvs[name]; pv != nil && usesPool(pv, p) {
			continue
		}
		id := job.GetLabels()[owner]
		if id == "" || name != "pvc-"+id {
			return blocked("Ambiguous ownership of Job/" + name)
		}
		_, dir := workerPath(job)
		if !config.ValidPath(dir) {
			return blocked("Invalid directory on Job/" + name)
		}
		held := slices.Contains(p.GetFinalizers(), provisioner+"/consumer-"+id)
		if annotations[reservation+id] != dir || (!held && p.GetDeletionTimestamp() == nil) {
			return c.restore(ctx, p, jobs, job, id, dir)
		}
	}
	root := field(p, "status", "mountPath")
	for name, pv := range pvs {
		if !usesPool(pv, p) {
			continue
		}
		id := pv.GetAnnotations()[owner]
		held := slices.Contains(p.GetFinalizers(), provisioner+"/consumer-"+id)
		relative, reserved := annotations[reservation+id]
		if p.GetDeletionTimestamp() != nil && !held {
			return blocked("Cannot restore consumer hold during deletion for PV/" + name)
		}
		if root != "" {
			dir, ok := strings.CutPrefix(field(pv, "spec", "local", "path"), root+"/")
			if !ok || !config.ValidPath(dir) {
				return blocked("Check mount path for PV/" + name)
			}
			relative = dir
		}
		if held && reserved && annotations[reservation+id] == relative {
			continue
		}
		return c.restore(ctx, p, volumes, pv, id, relative)
	}
	return done, nil
}

func (c reconciler) restore(ctx context.Context, p *object, r resource, source *object, id, dir string) (base.Result, error) {
	live, err := c.get(ctx, r, source.GetName())
	if err != nil {
		return base.Result{}, err
	}
	if live == nil || live.GetUID() != source.GetUID() || live.GetResourceVersion() != source.GetResourceVersion() {
		return pending, nil
	}
	return c.reserve(ctx, p, id, dir)
}

// Reserve the directory and protect the mount in one optimistic write.
// Competing controllers must re-read every reservation after a conflict.
func (c reconciler) reserve(ctx context.Context, p *object, id string, value any) (base.Result, error) {
	key := provisioner + "/consumer-" + id
	fs := slices.DeleteFunc(slices.Clone(p.GetFinalizers()), func(s string) bool { return s == key })
	if value != nil && (p.GetDeletionTimestamp() == nil || slices.Contains(p.GetFinalizers(), key)) {
		fs = append(fs, key)
	}
	patch, _ := json.Marshal(fields{"metadata": fields{"uid": string(p.GetUID()), "resourceVersion": p.GetResourceVersion(),
		"finalizers": fs, "annotations": fields{reservation + id: value},
	}})
	_, err := c.api(pools).Patch(ctx, p.GetName(), types.MergePatchType, patch, meta.PatchOptions{})
	return pending, err
}

func (c reconciler) provision(ctx context.Context, pvc, sc *object, pvs map[string]*object) (base.Result, error) {
	id := string(pvc.GetUID())
	name := sc.GetName()
	pool, parent := field(sc, "parameters", "pool"), field(sc, "parameters", "basePath")
	if pool == "" {
		return blocked("Missing StorageClass pool")
	}
	t, msg, err := c.resolve(ctx, pool)
	if err != nil {
		return base.Result{}, err
	}
	if msg != "" {
		return blocked(msg)
	}
	if !t.matches(sc, parent) || pvc.GetAnnotations()[selectedNode] != t.machine {
		return blocked("StorageClass or selected node disagrees with pool " + pool)
	}
	spec, _, _ := u.NestedMap(pvc.Object, "spec")
	if !reflect.DeepEqual(spec["accessModes"], []any{"ReadWriteOnce"}) ||
		spec["volumeMode"] != nil && spec["volumeMode"] != "Filesystem" ||
		spec["selector"] != nil || spec["dataSource"] != nil || spec["dataSourceRef"] != nil || spec["volumeAttributesClassName"] != nil {
		return blocked("Expected a plain ReadWriteOnce filesystem claim")
	}
	size, err := quantity.ParseQuantity(field(t.pool, "status", "capacity"))
	request, e := quantity.ParseQuantity(field(pvc, "spec", "resources", "requests", "storage"))
	if err != nil || e != nil || request.Sign() <= 0 || request.Cmp(size) > 0 {
		return blocked("Invalid request or insufficient pool capacity")
	}
	pvName := "pvc-" + id
	relative, exists := pvc.GetAnnotations()[existingPath]
	mode := "verify"
	if !exists {
		relative = path.Join(parent, pvName)
		mode = "create"
	}
	if !config.ValidPath(relative) {
		return blocked("Invalid pool-relative directory")
	}
	if pv := pvs[pvName]; pv != nil {
		if !usesPool(pv, t.pool) || field(pv, "spec", "claimRef", "uid") != id || field(pv, "spec", "local", "path") != path.Join(t.root, relative) {
			return blocked("Conflicting PV " + pvName)
		}
		return done, nil
	}
	// PVs protect published paths even when pool metadata has been lost.
	// Reservations also cover competing requests before a PV exists.
	fullPath := path.Join(t.root, relative)
	for name, pv := range pvs {
		if usesPool(pv, t.pool) && poolpath.Overlap(field(pv, "spec", "local", "path"), fullPath) {
			return blocked("Directory overlaps PV/" + name)
		}
	}
	annotations := t.pool.GetAnnotations()
	if key := poolpath.Conflict(annotations, reservation+id, relative); key != "" {
		return blocked("Directory overlaps " + strings.TrimPrefix(key, reservation))
	}
	if held, ok := annotations[reservation+id]; ok && held != relative {
		return blocked("Directory changed after reservation. Recreate the claim.")
	}
	if annotations[reservation+id] == "" || !slices.Contains(t.pool.GetFinalizers(), provisioner+"/consumer-"+id) {
		return c.reserve(ctx, t.pool, id, relative)
	}
	job, err := c.get(ctx, jobs, pvName)
	if err != nil {
		return base.Result{}, err
	}
	if job != nil {
		if !matchesJob(job, t, id, mode, relative) {
			return blocked("Conflicting worker " + pvName)
		}
		if condition(job, "Failed")["status"] == "True" {
			return blocked("Inspect and delete failed Job/" + pvName + " to retry")
		}
		if job.GetDeletionTimestamp() != nil || condition(job, "Complete")["status"] != "True" {
			return blocked("Waiting for Job/" + pvName)
		}
	}
	// A scheduling change or withdrawal invalidates the preparation request.
	for r, old := range map[resource]*object{claims: pvc, classes: sc, pools: t.pool, nodes: t.node} {
		live, err := c.client.Resource(r).Namespace(old.GetNamespace()).Get(ctx, old.GetName(), meta.GetOptions{})
		if err != nil {
			return base.Result{}, err
		}
		if live.GetUID() != old.GetUID() || live.GetResourceVersion() != old.GetResourceVersion() || live.GetDeletionTimestamp() != nil {
			return pending, nil
		}
	}
	if job == nil {
		_, err = c.api(jobs).Create(ctx, c.job(t, id, mode, relative), meta.CreateOptions{})
		return pending, err
	}
	volume := &object{Object: fields{
		"apiVersion": "v1", "kind": "PersistentVolume",
		"metadata": fields{"name": pvName, "annotations": fields{owner: id, poolUID: string(t.pool.GetUID()), "pv.kubernetes.io/provisioned-by": provisioner}},
		"spec": fields{
			"storageClassName": name, "persistentVolumeReclaimPolicy": "Retain",
			"capacity": fields{"storage": request.String()}, "volumeMode": "Filesystem", "accessModes": spec["accessModes"],
			"claimRef": fields{"apiVersion": "v1", "kind": "PersistentVolumeClaim", "namespace": pvc.GetNamespace(), "name": pvc.GetName(), "uid": id},
			"local":    fields{"path": fullPath},
			"nodeAffinity": fields{"required": fields{"nodeSelectorTerms": []any{fields{
				"matchExpressions": []any{fields{"key": hostname, "operator": "In", "values": []any{t.host}}},
			}}}},
		},
	}}
	_, err = c.api(volumes).Create(ctx, volume, meta.CreateOptions{})
	return pending, err
}

// The retained PV outlives both its class and its claim. Never delete data,
// delete a PV, or edit claimRef. Drain workers before releasing the pool.
func (c reconciler) cleanup(ctx context.Context, p *object, id string, waiting bool) (base.Result, error) {
	name := "pvc-" + id
	pv, err := c.get(ctx, volumes, name)
	if err != nil {
		return base.Result{}, err
	}
	if pv == nil && waiting && p.GetDeletionTimestamp() == nil {
		return done, nil
	}
	job, err := c.get(ctx, jobs, name)
	if err != nil {
		return base.Result{}, err
	}
	if job != nil {
		if job.GetLabels()[owner] != id || !meta.IsControlledBy(job, p) {
			return blocked("Ambiguous ownership of Job/" + name)
		}
		if job.GetDeletionTimestamp() != nil {
			return blocked("Waiting for worker cleanup")
		}
		uid, rv := job.GetUID(), job.GetResourceVersion()
		return pending, c.api(jobs).Delete(ctx, name, meta.DeleteOptions{PropagationPolicy: new(meta.DeletePropagationForeground), Preconditions: &meta.Preconditions{UID: &uid, ResourceVersion: &rv}})
	}
	if pv != nil {
		if usesPool(pv, p) {
			return done, nil
		}
		// A reused name is not ownership. Release only when the replacement
		// clearly uses a different path. Never mutate the foreign volume.
		root := field(p, "status", "mountPath")
		dir := p.GetAnnotations()[reservation+id]
		other := field(pv, "spec", "local", "path")
		if !path.IsAbs(root) || !config.ValidPath(dir) || !path.IsAbs(other) || poolpath.Overlap(path.Join(root, dir), path.Clean(other)) {
			return blocked("Check conflicting PV/" + name + " before releasing the pool")
		}
		if waiting && p.GetDeletionTimestamp() == nil {
			return blocked("Conflicting PV/" + name)
		}
	}
	return c.reserve(ctx, p, id, nil)
}
