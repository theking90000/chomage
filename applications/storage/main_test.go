package main

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
	"github.com/theking90000/chomage/packages/resources/server"
	poolpath "github.com/theking90000/chomage/packages/storagepool/reservation"
	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	storage "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

type inventory struct{ ctx context.Context }

func (i *inventory) Reconcile(ctx context.Context) (base.Result, error) {
	i.ctx = ctx
	return base.Result{State: base.Converged}, nil
}

func local() *object {
	return &object{Object: fields{"apiVersion": "storage.chomage.dev/v1", "kind": "LocalStorageClass", "metadata": fields{"name": "photos"}, "spec": fields{"pool": "data"}}}
}

func TestAdmission(t *testing.T) {
	if testing.Short() {
		t.Skip("embedded API")
	}
	var host server.Reconciler
	defer host.Destroy()
	var inv inventory
	ctx := server.WithChild(t.Context(), compose.Group{resources.Definitions(os.DirFS("chart/crds")), resources.Definitions(os.DirFS("../../packages/storagepool/crds")), &inv})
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
	for _, spec := range []fields{{}, {"pool": "data", "basePath": "../other"}, {"pool": "data", "basePath": "/tmp"}, {"pool": "data", "basePath": "dir//nested"}} {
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
	o.Object["spec"].(fields)["basePath"] = "dir"
	if _, err := api.Update(ctx, o, meta.UpdateOptions{}); !apierrors.IsInvalid(err) {
		t.Fatal("mutable", err)
	}
	o = local()
	o.SetName("second")
	o.Object["spec"] = fields{"pool": "data", "basePath": "family/photos"}
	if _, err := api.Create(ctx, o, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	// Two provisioners observe the same free directory before either writes.
	pool, err := client.Resource(pools).Create(ctx, &object{Object: fields{
		"apiVersion": "storage.chomage.dev/v1", "kind": "StoragePool", "metadata": fields{"name": "data"},
		"spec": fields{"machine": "beacon", "system": fields{}},
	}}, meta.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	c := reconciler{client: client}
	if _, err = c.reserve(ctx, pool, "one", "photos"); err != nil {
		t.Fatal(err)
	}
	if _, err = c.reserve(ctx, pool, "two", "photos/child"); !apierrors.IsConflict(err) {
		t.Fatal("stale reservation succeeded", err)
	}
	live, err := c.get(ctx, pools, "data")
	if err != nil || live.GetAnnotations()[reservation+"one"] != "photos" || !slices.Contains(live.GetFinalizers(), provisioner+"/consumer-one") {
		t.Fatal(live, err)
	}

}

type fixture struct {
	*testing.T
	reconciler
	k *fake.FakeDynamicClient
}

func setup(t *testing.T) *fixture {
	o := local()
	o.SetUID("class")
	o.Object["spec"].(fields)["basePath"] = "applications"
	o.SetGeneration(1)
	pool := &object{Object: fields{"apiVersion": "storage.chomage.dev/v1", "kind": "StoragePool", "metadata": fields{"name": "data", "uid": "pool", "generation": int64(1)}, "spec": fields{"machine": "beacon"}, "status": fields{"mountPath": "/srv/volumes/custom", "capacity": "40Gi", "conditions": []any{fields{"type": "Ready", "status": "True", "observedGeneration": int64(1), "lastTransitionTime": "2026-01-01T00:00:00Z"}}}}}
	node := &object{Object: fields{"apiVersion": "v1", "kind": "Node", "metadata": fields{"name": "beacon", "uid": "node", "labels": fields{"kubernetes.io/hostname": "host-1"}}}}
	k := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{nodes: "NodeList", volumes: "PersistentVolumeList", jobs: "JobList", claims: "PersistentVolumeClaimList", locals: "LocalStorageClassList", pools: "StoragePoolList"}, o, pool, node)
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
func (f *fixture) settle() base.Result {
	f.Helper()
	for range 20 {
		r, err := f.Reconcile(f.Context())
		if err != nil {
			f.Fatal(err)
		}
		if r.State != base.Pending {
			return r
		}
	}
	f.Fatal("did not settle")
	return base.Result{}
}

func (f *fixture) claim(id, relative string) *object {
	f.Helper()
	o := &object{Object: fields{
		"apiVersion": "v1", "kind": "PersistentVolumeClaim",
		"metadata": fields{"namespace": "apps", "name": id, "uid": id},
		"spec":     fields{"storageClassName": "photos", "accessModes": []any{"ReadWriteOnce"}, "resources": fields{"requests": fields{"storage": "5Gi"}}},
		"status":   fields{"phase": "Pending"},
	}}
	a := map[string]string{selectedNode: "beacon", "volume.kubernetes.io/storage-provisioner": provisioner}
	if relative != "" {
		a[existingPath] = relative
	}
	o.SetAnnotations(a)
	if _, err := f.k.Resource(claims).Namespace("apps").Create(f.Context(), o, meta.CreateOptions{}); err != nil {
		f.Fatal(err)
	}
	return o
}

func (f *fixture) finish(id string) {
	f.Helper()
	j := f.read(jobs, "pvc-"+id)
	if j == nil {
		f.Fatal("missing worker")
	}
	j.Object["status"] = fields{"conditions": []any{fields{"type": "Complete", "status": "True"}}}
	f.save(jobs, j)
	f.settle()
}
func (f *fixture) remove(r resource, name string) {
	f.Helper()
	api := f.api(r)
	if r == claims {
		api = f.k.Resource(r).Namespace("apps")
	}
	if err := api.Delete(f.Context(), name, meta.DeleteOptions{}); err != nil {
		f.Fatal(err)
	}
}

func TestDynamic(t *testing.T) {
	f := setup(t)
	pvc := f.claim("one", "")
	save := func() {
		if _, err := f.k.Resource(claims).Namespace("apps").Update(t.Context(), pvc, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, selected := range []string{"", "wrong"} {
		pvc.SetAnnotations(map[string]string{selectedNode: selected})
		save()
		f.settle()
		if f.read(jobs, "pvc-one") != nil || len(f.read(pools, "data").GetFinalizers()) > 0 {
			t.Fatal("provisioned on wrong node")
		}
	}
	sc := f.read(classes, "photos")
	var class storage.StorageClass
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(sc.Object, &class); err != nil {
		t.Fatal(err)
	}
	if !meta.IsControlledBy(sc, f.read(locals, "photos")) || field(sc, "parameters", "pool") != "data" || field(sc, "parameters", "basePath") != "applications" || field(sc, "volumeBindingMode") != "WaitForFirstConsumer" || field(sc, "reclaimPolicy") != "Retain" || class.AllowedTopologies[0].MatchLabelExpressions[0].Values[0] != "host-1" {
		t.Fatal(sc)
	}
	pvc.SetAnnotations(map[string]string{selectedNode: "beacon"})
	save()
	f.settle()
	var j batch.Job
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(f.read(jobs, "pvc-one").Object, &j); err != nil {
		t.Fatal(err)
	}
	pod := j.Spec.Template.Spec
	if pod.NodeName != "beacon" || pod.Volumes[0].HostPath.Path != "/srv/volumes/custom" || !slices.Equal(pod.Containers[0].Args, []string{"create", "applications/pvc-one"}) || f.read(volumes, "pvc-one") != nil {
		t.Fatal(pod)
	}
	f.finish("one")
	var v core.PersistentVolume
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(f.read(volumes, "pvc-one").Object, &v); err != nil {
		t.Fatal(err)
	}
	s := v.Spec
	if s.Local.Path != "/srv/volumes/custom/applications/pvc-one" || s.StorageClassName != "photos" || s.PersistentVolumeReclaimPolicy != "Retain" || s.Capacity.Storage().String() != "5Gi" || s.ClaimRef.UID != "one" || s.ClaimRef.Namespace != "apps" || s.NodeAffinity.Required.NodeSelectorTerms[0].MatchExpressions[0].Values[0] != "host-1" || f.read(jobs, "pvc-one") != nil {
		t.Fatal(s)
	}
	f.k.ClearActions()
	if r := f.settle(); r.State != base.Converged {
		t.Fatal(r)
	}
	for _, a := range f.k.Actions() {
		if a.GetVerb() != "list" && a.GetVerb() != "get" {
			t.Fatal(a)
		}
	}
}

func TestExclusiveUntilPVRemoval(t *testing.T) {
	f := setup(t)
	f.claim("first", "photos/vacation")
	f.settle()
	var j batch.Job
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(f.read(jobs, "pvc-first").Object, &j); err != nil {
		t.Fatal(err)
	}
	c := j.Spec.Template.Spec.Containers[0]
	if !c.VolumeMounts[0].ReadOnly || !slices.Equal(c.Args, []string{"verify", "photos/vacation"}) {
		t.Fatal(c)
	}
	for id, p := range map[string]string{"same": "photos/vacation", "child": "photos/vacation/a", "parent": "photos"} {
		f.claim(id, p)
		if r := f.settle(); !strings.Contains(r.Message, "overlaps") || f.read(jobs, "pvc-"+id) != nil {
			t.Fatal(r)
		}
		f.remove(claims, id)
	}
	f.finish("first")
	f.remove(claims, "first")
	pv := f.read(volumes, "pvc-first")
	pv.Object["status"] = fields{"phase": "Released"}
	f.save(volumes, pv)
	f.claim("second", "photos/vacation")
	f.remove(locals, "photos")
	f.settle()
	if f.read(jobs, "pvc-second") != nil || f.read(volumes, "pvc-first") == nil || len(f.read(pools, "data").GetFinalizers()) != 1 {
		t.Fatal("lost retained volume protection")
	}
	f.remove(volumes, "pvc-first")
	f.settle()
	if f.read(jobs, "pvc-second") == nil {
		t.Fatal("reservation did not drain")
	}
	f.remove(claims, "second")
	f.settle()
	if f.read(jobs, "pvc-second") != nil || len(f.read(pools, "data").GetFinalizers()) != 0 {
		t.Fatal("orphaned reservation")
	}
}

func TestRecoverRetainedVolumes(t *testing.T) {
	f := setup(t)
	for _, id := range []string{"photos", "other"} {
		f.claim(id, id)
		f.settle()
		f.finish(id)
		f.remove(claims, id)
	}
	p := f.read(pools, "data")
	p.SetAnnotations(nil)
	p.SetFinalizers([]string{"example.org/unrelated"})
	f.save(pools, p)
	f.claim("new", "photos/trip")
	if r := f.settle(); !strings.Contains(r.Message, "overlaps") || f.read(jobs, "pvc-new") != nil {
		t.Fatal(r)
	}
	f.remove(claims, "new")
	f.remove(locals, "photos")
	f.remove(classes, "photos")
	p = f.read(pools, "data")
	p.SetFinalizers([]string{"example.org/unrelated"})
	f.save(pools, p)
	f.settle()
	p = f.read(pools, "data")
	for _, id := range []string{"photos", "other"} {
		if p.GetAnnotations()[reservation+id] != id || !slices.Contains(p.GetFinalizers(), provisioner+"/consumer-"+id) {
			t.Fatal(p)
		}
	}
	if !slices.Contains(p.GetFinalizers(), "example.org/unrelated") {
		t.Fatal("lost unrelated finalizer")
	}
	f.k.ClearActions()
	f.settle()
	reads := map[resource]int{}
	for _, a := range f.k.Actions() {
		if a.GetVerb() != "list" {
			t.Fatal(a)
		}
		reads[a.GetResource()]++
	}
	if reads[volumes] != 1 || reads[jobs] != 1 {
		t.Fatal(reads)
	}
	p.SetUID("replacement")
	p.SetAnnotations(nil)
	p.SetFinalizers(nil)
	f.save(pools, p)
	f.settle()
	if len(f.read(pools, "data").GetFinalizers()) != 0 {
		t.Fatal("protected a replacement pool")
	}
}

func TestClassIndependentOfClaimInventory(t *testing.T) {
	f := setup(t)
	denied := errors.New("PVC list denied")
	f.k.PrependReactor("list", "persistentvolumeclaims", func(ktesting.Action) (bool, runtime.Object, error) { return true, nil, denied })
	for range 2 {
		if _, err := f.Reconcile(t.Context()); !errors.Is(err, denied) {
			t.Fatal(err)
		}
	}
	if f.read(classes, "photos") == nil || condition(f.read(locals, "photos"), "Ready")["status"] != "True" {
		t.Fatal("class reconciliation stalled")
	}
}

func TestProtection(t *testing.T) {
	for _, relative := range []string{"../outside", "/absolute", "a//b"} {
		f := setup(t)
		f.claim("test", relative)
		if r := f.settle(); r.State != base.Blocked || f.read(jobs, "pvc-test") != nil {
			t.Fatal(relative, r)
		}
	}
	f := setup(t)
	f.claim("test", "")
	f.settle()
	job := f.read(jobs, "pvc-test")
	job.SetLabels(nil)
	f.save(jobs, job)
	pool := f.read(pools, "data")
	now := meta.Now()
	pool.SetDeletionTimestamp(&now)
	f.save(pools, pool)
	f.settle()
	if !slices.Contains(f.read(pools, "data").GetFinalizers(), provisioner+"/consumer-test") {
		t.Fatal("released ambiguous worker")
	}
}

func TestConcurrentRequestsAndClassWithdrawal(t *testing.T) {
	f := setup(t)
	f.settle()
	f.claim("a", "media")
	f.claim("b", "media/sub")
	f.claim("c", "media2")
	if r := f.settle(); !strings.Contains(r.Message, "overlaps") {
		t.Fatal(r)
	}
	if (f.read(jobs, "pvc-a") == nil) == (f.read(jobs, "pvc-b") == nil) || f.read(jobs, "pvc-c") == nil {
		t.Fatal("expected one overlapping request and one sibling to prepare")
	}
	// Simulate garbage collection after the class is withdrawn.
	f.remove(locals, "photos")
	f.remove(classes, "photos")
	f.settle()
	if len(f.read(pools, "data").GetFinalizers()) != 0 {
		t.Fatal("stale worker holds")
	}
}

func TestUnavailablePoolAndClassDrift(t *testing.T) {
	f := setup(t)
	f.settle()
	f.claim("test", "")
	p := f.read(pools, "data")
	p.SetGeneration(2)
	f.save(pools, p)
	f.settle()
	if condition(f.read(locals, "photos"), "Ready")["reason"] != "PoolNotReady" || f.read(jobs, "pvc-test") != nil {
		t.Fatal("used stale pool")
	}
	p.SetGeneration(1)
	f.save(pools, p)
	sc := f.read(classes, "photos")
	sc.Object["reclaimPolicy"] = "Delete"
	f.save(classes, sc)
	f.settle()
	if condition(f.read(locals, "photos"), "Ready")["reason"] != "ClassConflict" || f.read(jobs, "pvc-test") != nil {
		t.Fatal("used incompatible class")
	}
}

func TestCancelledWorkerWithoutReservation(t *testing.T) {
	f := setup(t)
	f.claim("one", "media/$photos")
	f.settle()
	p := f.read(pools, "data")
	p.SetAnnotations(nil)
	p.SetFinalizers(append(p.GetFinalizers(), "storage.chomage.dev/consumer-other"))
	f.save(pools, p)
	f.remove(claims, "one")
	f.settle()
	if f.read(jobs, "pvc-one") != nil || !slices.Equal(f.read(pools, "data").GetFinalizers(), []string{"storage.chomage.dev/consumer-other"}) {
		t.Fatal("worker or hold leaked, or unrelated hold removed")
	}
}

func TestWorkerProtectsPathBeforePublication(t *testing.T) {
	f := setup(t)
	f.claim("z", "media/$photos")
	f.settle()
	p := f.read(pools, "data")
	p.SetAnnotations(nil)
	p.SetFinalizers(nil)
	f.save(pools, p)
	f.claim("a", "media")
	f.settle()
	p = f.read(pools, "data")
	if f.read(jobs, "pvc-a") != nil || p.GetAnnotations()[reservation+"z"] != "media/$photos" || !slices.Contains(p.GetFinalizers(), provisioner+"/consumer-z") {
		t.Fatal("worker lost exclusive access", p)
	}
}

func TestForeignPVReplacement(t *testing.T) {
	for _, dir := range []string{"/different", "/srv/volumes/custom/media"} {
		t.Run(dir, func(t *testing.T) {
			f := setup(t)
			f.claim("one", "media")
			f.settle()
			f.finish("one")
			f.remove(claims, "one")
			f.remove(volumes, "pvc-one")
			foreign := &object{Object: fields{"apiVersion": "v1", "kind": "PersistentVolume", "metadata": fields{"name": "pvc-one", "uid": "foreign"}, "spec": fields{"local": fields{"path": dir}}}}
			if _, err := f.api(volumes).Create(t.Context(), foreign, meta.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			r := f.settle()
			held := len(f.read(pools, "data").GetFinalizers()) > 0
			if dir == "/different" && held {
				t.Fatal("unrelated replacement pins pool")
			}
			if dir != "/different" && (!held || r.State != base.Blocked || !strings.Contains(r.Message, "pvc-one")) {
				t.Fatal("ambiguous replacement not reported", r)
			}
			if pv := f.read(volumes, "pvc-one"); pv == nil || pv.GetUID() != "foreign" || len(pv.GetAnnotations()) != 0 {
				t.Fatal("modified foreign PV")
			}
		})
	}
}

func TestPoolWithdrawalDuringWorkerRecovery(t *testing.T) {
	f := setup(t)
	f.claim("one", "")
	f.settle()
	p := f.read(pools, "data")
	p.SetAnnotations(nil)
	now := meta.Now()
	p.SetDeletionTimestamp(&now)
	f.save(pools, p)
	f.k.ClearActions()
	f.settle()
	if f.read(jobs, "pvc-one") != nil || len(f.read(pools, "data").GetFinalizers()) > 0 || f.read(volumes, "pvc-one") != nil {
		t.Fatal("pool withdrawal did not drain pending worker")
	}
	drained := false
	for _, a := range f.k.Actions() {
		if a.Matches("delete", "jobs") {
			drained = true
		}
		if a.Matches("patch", "storagepools") && !drained && !strings.Contains(string(a.(ktesting.PatchAction).GetPatch()), provisioner+"/consumer-one") {
			t.Fatal("released pool before worker deletion")
		}
	}
}

func TestForeignPoolReservation(t *testing.T) {
	f := setup(t)
	p := f.read(pools, "data")
	key := poolpath.Prefix("archive.storage.chomage.dev") + "one"
	p.SetAnnotations(map[string]string{key: "archive/photos"})
	f.save(pools, p)
	f.claim("one", "archive")
	f.settle()
	if f.read(jobs, "pvc-one") != nil || f.read(pools, "data").GetAnnotations()[key] != "archive/photos" {
		t.Fatal("foreign reservation was reused or released")
	}
}
