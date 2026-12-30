package main

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
)

type inventory struct{ ctx context.Context }

func (i *inventory) Reconcile(ctx context.Context) (base.Result, error) {
	i.ctx = ctx
	return base.Result{State: base.Converged}, nil
}

func local() *object {
	return &object{Object: fields{"apiVersion": "storage.chomage.dev/v1", "kind": "LocalStorage", "metadata": fields{"name": "photos"}, "spec": fields{"pool": "data"}}}
}

func TestAdmission(t *testing.T) {
	if testing.Short() {
		t.Skip("embedded API")
	}
	var host server.Reconciler
	defer host.Destroy()
	var inv inventory
	ctx := server.WithChild(t.Context(), compose.Group{resources.Definitions(os.DirFS("chart/crds")), &inv})
	for _, want := range []base.State{base.Pending, base.Converged} {
		if res, err := host.Reconcile(ctx); err != nil || res.State != want {
			t.Fatal(res, err)
		}
	}
	client, err := resources.ClientFromContext(inv.ctx)
	if err != nil {
		t.Fatal(err)
	}
	api := client.Resource(locals)
	for _, spec := range []fields{{}, {"pool": "data", "path": "../other"}, {"pool": "data", "path": "dir//nested"}, {"pool": "data", "capacity": "-2Gi"}, {"pool": "data", "capacity": "oops"}, {"pool": "data", "target": fields{"name": "X"}}} {
		o := local()
		o.Object["spec"] = spec
		if _, err := api.Create(ctx, o, meta.CreateOptions{}); !apierrors.IsInvalid(err) {
			t.Fatal(spec, err)
		}
	}
	o, err := api.Create(ctx, local(), meta.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	o.Object["spec"].(fields)["capacity"] = "1Gi"
	if _, err := api.Update(ctx, o, meta.UpdateOptions{}); !apierrors.IsInvalid(err) {
		t.Fatal("mutable", err)
	}
	o = local()
	o.SetName("second")
	o.Object["spec"] = fields{"pool": "data", "capacity": "20Gi", "path": "family/photos", "target": fields{"name": "family-photos"}}
	if _, err := api.Create(ctx, o, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

type fixture struct {
	*testing.T
	reconciler
	k *fake.FakeDynamicClient
}

func setup(t *testing.T) *fixture {
	o := local()
	o.SetUID("unique")
	o.SetGeneration(1)
	pool := &object{Object: fields{"apiVersion": "storage.chomage.dev/v1", "kind": "StoragePool", "metadata": fields{"name": "data", "uid": "pool", "generation": int64(1)}, "spec": fields{"machine": "beacon"}, "status": fields{"mountPath": "/var/mnt/data", "filesystemUUID": "abc", "hardwareUUID": "xyz", "capacity": "40Gi", "conditions": []any{fields{"type": "Ready", "status": "True", "observedGeneration": int64(1), "lastTransitionTime": "2026-01-01T00:00:00Z"}}}}}
	node := &object{Object: fields{"apiVersion": "v1", "kind": "Node", "metadata": fields{"name": "beacon", "uid": "node", "labels": fields{"kubernetes.io/hostname": "host-1"}}}}
	k := fake.NewSimpleDynamicClient(runtime.NewScheme(), o, pool, node)
	return &fixture{t, reconciler{k, "chomage-storage", "storage:test"}, k}
}
func (f *fixture) read(r resource, name string) *object {
	f.Helper()
	o, err := f.get(f.Context(), r, name)
	if err != nil {
		f.Fatal(err)
	}
	return o
}
func (f *fixture) save(r resource, o *object) {
	f.Helper()
	if _, err := f.api(r).Update(f.Context(), o, meta.UpdateOptions{}); err != nil {
		f.Fatal(err)
	}
}
func (f *fixture) settle(reason string) {
	f.Helper()
	for range 12 {
		res, err := f.Reconcile(f.Context())
		if err != nil {
			f.Fatal(err)
		}
		if res.State == base.Pending {
			continue
		}
		if o := f.read(locals, "photos"); reason != "" && condition(o, "Ready")["reason"] != reason {
			f.Fatalf("want %s, got %v", reason, o.Object["status"])
		}
		return
	}
	f.Fatal("did not settle")
}
func (f *fixture) finish(kind string) {
	f.Helper()
	j := f.read(jobs, "storage-unique")
	if j == nil {
		f.Fatal("missing job")
	}
	j.Object["status"] = fields{"conditions": []any{fields{"type": kind, "status": "True"}}}
	f.save(jobs, j)
}

func TestLifecycle(t *testing.T) {
	f := setup(t)
	f.settle("DirectoryPending")
	if f.read(volumes, "photos") != nil || !slices.Contains(f.read(pools, "data").GetFinalizers(), "storage.chomage.dev/consumer-unique") {
		t.Fatal("unprotected or premature publication")
	}
	var job batch.Job
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(f.read(jobs, "storage-unique").Object, &job); err != nil {
		t.Fatal(err)
	}
	pod := job.Spec.Template.Spec
	if pod.NodeName != "beacon" || *pod.AutomountServiceAccountToken || pod.Volumes[0].HostPath.Path != "/var/mnt/data" || *pod.Volumes[0].HostPath.Type != core.HostPathDirectory || !slices.Equal(pod.Containers[0].Args, []string{"worker", "photos", "abc"}) {
		t.Fatal(pod)
	}
	f.finish("Complete")
	f.settle("Provisioned")
	pv := f.read(volumes, "photos")
	var v core.PersistentVolume
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(pv.Object, &v); err != nil {
		t.Fatal(err)
	}
	s := v.Spec
	if s.Local.Path != "/var/mnt/data/photos" || s.NodeAffinity.Required.NodeSelectorTerms[0].MatchExpressions[0].Values[0] != "host-1" || s.Capacity.Storage().String() != "40Gi" || s.StorageClassName != "" || *s.VolumeMode != "Filesystem" || s.PersistentVolumeReclaimPolicy != "Retain" || !slices.Equal(s.AccessModes, []core.PersistentVolumeAccessMode{core.ReadWriteOnce}) {
		t.Fatal(s)
	}
	pool := f.read(pools, "data")
	pool.Object["status"].(fields)["capacity"] = "80Gi"
	f.save(pools, pool)
	f.k.ClearActions()
	f.settle("Provisioned")
	for _, action := range f.k.Actions() {
		if action.GetVerb() != "get" && action.GetVerb() != "list" {
			t.Fatal("write at convergence", action)
		}
	}
	pv.Object["status"] = fields{"phase": "Bound"}
	pv.Object["spec"].(fields)["claimRef"] = fields{"name": "consumer", "namespace": "default"}
	f.save(volumes, pv)
	f.settle("Provisioned")
	o := f.read(locals, "photos")
	now := meta.Now()
	o.SetDeletionTimestamp(&now)
	f.save(locals, o)
	f.settle("VolumeBound")
	if f.read(volumes, "photos") == nil {
		t.Fatal("deleted bound volume")
	}
	pv.Object["status"] = fields{"phase": "Released"}
	f.save(volumes, pv)
	f.settle("")
	if f.read(volumes, "photos") != nil || f.read(jobs, "storage-unique") != nil || len(f.read(pools, "data").GetFinalizers()) != 0 || len(f.read(locals, "photos").GetFinalizers()) != 0 {
		t.Fatal("withdrawal incomplete")
	}
}

func TestProtection(t *testing.T) {
	for reason, change := range map[string]func(*fixture){
		"InvalidCapacity": func(f *fixture) {
			o := f.read(locals, "photos")
			o.Object["spec"].(fields)["capacity"] = "41Gi"
			f.save(locals, o)
		},
		"PoolReadOnly": func(f *fixture) {
			p := f.read(pools, "data")
			p.Object["spec"].(fields)["readOnly"] = true
			f.save(pools, p)
		},
		"PoolNotReady": func(f *fixture) { p := f.read(pools, "data"); p.SetGeneration(2); f.save(pools, p) },
		"PoolNotFound": func(f *fixture) {
			if err := f.api(pools).Delete(f.Context(), "data", meta.DeleteOptions{}); err != nil {
				f.Fatal(err)
			}
		},
		"PathConflict": func(f *fixture) {
			o := local()
			o.SetUID("other")
			o.SetName("other")
			o.Object["spec"].(fields)["path"] = "photos/private"
			if _, err := f.api(locals).Create(f.Context(), o, meta.CreateOptions{}); err != nil {
				f.Fatal(err)
			}
		},
		"VolumeConflict": func(f *fixture) {
			v := &object{Object: fields{"apiVersion": "v1", "kind": "PersistentVolume", "metadata": fields{"name": "photos"}}}
			if _, err := f.api(volumes).Create(f.Context(), v, meta.CreateOptions{}); err != nil {
				f.Fatal(err)
			}
		},
	} {
		t.Run(reason, func(t *testing.T) {
			f := setup(t)
			change(f)
			f.settle(reason)
			if f.read(jobs, "storage-unique") != nil || len(f.read(locals, "photos").GetFinalizers()) != 0 {
				t.Fatal("created effects")
			}
		})
	}
}

func TestRetainAndRecovery(t *testing.T) {
	f := setup(t)
	o := f.read(locals, "photos")
	o.Object["spec"] = fields{"pool": "data", "capacity": "10Gi", "path": "a/b", "target": fields{"name": "custom"}}
	f.save(locals, o)
	f.settle("DirectoryPending")
	f.finish("Failed")
	f.settle("DirectoryFailed")
	if err := f.api(jobs).Delete(t.Context(), "storage-unique", meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	f.settle("DirectoryPending")
	f.finish("Complete")
	f.settle("Provisioned")
	pv := f.read(volumes, "custom")
	if field(pv, "spec", "local", "path") != "/var/mnt/data/a/b" || field(pv, "spec", "capacity", "storage") != "10Gi" {
		t.Fatal(pv)
	}
	if err := f.api(volumes).Delete(t.Context(), "custom", meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	f.settle("DirectoryPending")
	f.finish("Complete")
	f.settle("Provisioned")
	p := f.read(pools, "data")
	p.Object["status"].(fields)["filesystemUUID"] = "another"
	f.save(pools, p)
	f.settle("IdentityMismatch")
	p.Object["status"].(fields)["filesystemUUID"] = "abc"
	f.save(pools, p)
	pv = f.read(volumes, "custom")
	pv.Object["status"] = fields{"phase": "Released"}
	pv.Object["spec"].(fields)["claimRef"] = fields{"name": "former"}
	f.save(volumes, pv)
	f.settle("Released")
	if field(f.read(volumes, "custom"), "spec", "claimRef", "name") != "former" {
		t.Fatal("lost claim history")
	}
	if err := f.api(volumes).Delete(t.Context(), "custom", meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	f.settle("VolumeConflict")
}

func TestRemountAndReplacement(t *testing.T) {
	f := setup(t)
	f.settle("DirectoryPending")
	f.finish("Complete")
	f.settle("Provisioned")
	p := f.read(pools, "data")
	p.Object["status"].(fields)["conditions"].([]any)[0].(fields)["lastTransitionTime"] = "2026-02-01T00:00:00Z"
	f.save(pools, p)
	f.settle("DirectoryPending")
	if f.read(volumes, "photos") == nil {
		t.Fatal("removed PV during recheck")
	}
	f.finish("Complete")
	f.settle("Provisioned")
	pv := f.read(volumes, "photos")
	pv.SetUID("replacement")
	f.save(volumes, pv)
	f.settle("VolumeConflict")
	o := f.read(locals, "photos")
	now := meta.Now()
	o.SetDeletionTimestamp(&now)
	f.save(locals, o)
	f.settle("VolumeConflict")
	if f.read(volumes, "photos") == nil || len(f.read(pools, "data").GetFinalizers()) == 0 {
		t.Fatal("deleted replacement or released its backing pool")
	}
}
