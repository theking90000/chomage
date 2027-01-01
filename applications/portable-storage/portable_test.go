package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/container-storage-interface/spec/lib/go/csi"
	poolpath "github.com/theking90000/chomage/packages/storagepool/reservation"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic/fake"
	fw "k8s.io/kube-scheduler/framework"
	"k8s.io/kubernetes/pkg/scheduler/framework"
)

var (
	_ fw.PreFilterPlugin   = (*plugin)(nil)
	_ fw.FilterPlugin      = (*plugin)(nil)
	_ fw.ScorePlugin       = (*plugin)(nil)
	_ fw.ReservePlugin     = (*plugin)(nil)
	_ fw.PreBindPlugin     = (*plugin)(nil)
	_ fw.EnqueueExtensions = (*plugin)(nil)
)

func testPool(node string) *object {
	return &object{Object: fields{"apiVersion": group + "/v1", "kind": "StoragePool", "metadata": fields{"name": node, "uid": node, "resourceVersion": "1", "generation": int64(1), "labels": fields{"disk": "ssd"}}, "spec": fields{"machine": node}, "status": fields{"capacity": "10Gi", "mountPath": "/var/mnt/" + node, "conditions": []any{fields{"type": "Ready", "status": "True", "observedGeneration": int64(1)}}}}}
}
func testVolume() *volume {
	v := &volume{TypeMeta: meta.TypeMeta{APIVersion: group + "/v1", Kind: "PortableVolume"}, ObjectMeta: meta.ObjectMeta{Name: "pvc-aaa"}, Spec: spec{UID: "aaa", Claim: "library", Namespace: "test", Class: "fast", Bytes: 6 << 30, RepositoryID: strings.Repeat("a", 64)}, State: state{Phase: "Detached"}}
	v.Spec.Policy.PoolSelector.MatchLabels = map[string]string{"disk": "ssd"}
	v.Spec.Policy.Timeout = "10m"
	return v
}
func testBudget() *budget {
	return &budget{samples: map[string]sample{"a/a": {1, 10 << 30, 10 << 30, 100}, "b/b": {2, 10 << 30, 10 << 30, 100}}}
}
func capacityMap(nodes ...string) *object {
	data := fields{}
	for _, node := range nodes {
		report, _ := json.Marshal(map[string]sample{node: {1, 10 << 30, 10 << 30, time.Now().Unix()}})
		data[node] = string(report)
	}
	return &object{Object: fields{"apiVersion": "v1", "kind": "ConfigMap", "metadata": fields{"name": "capacity", "namespace": namespace}, "data": data}}
}
func TestEligibilityAndCache(t *testing.T) {
	v := testVolume()
	v.State.Backup = strings.Repeat("a", 64)
	v.State.Cache = []copyInfo{{UID: "b", Snapshot: v.State.Backup, Until: 200}}
	p := plan{[]*volume{v}, []object{*testPool("a"), *testPool("b")}, 100, testBudget()}
	if _, score, e := p.choose("b"); e != nil || score != 100 {
		t.Fatal(score, e)
	}
	if _, score, e := p.choose("a"); e != nil || score != 0 {
		t.Fatal(score, e)
	}
	v.State.Phase = "Attached"
	v.State.Placement.Node = "a"
	v.State.Placement.UID = "a"
	if _, _, e := p.choose("b"); e == nil {
		t.Fatal("cache overrode ownership")
	}
	v.State.Phase = "Detaching"
	if _, _, e := p.choose("a"); e == nil {
		t.Fatal("final backup raced a new reservation")
	}
	v.State.release()
	other := testVolume()
	other.Name = "pvc-bbb"
	p.requests = append(p.requests, other)
	if _, _, e := p.choose("a"); e == nil {
		t.Fatal("overcommitted pool")
	}
	pool := testPool("a")
	pool.SetAnnotations(map[string]string{poolpath.Prefix("archive.storage.chomage.dev") + "local": "portable/test"})
	if eligible(pool, v, "a") {
		t.Fatal("overlapping local reservation")
	}
}
func TestConcurrentFirstConsumers(t *testing.T) {
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{pools: "StoragePoolList", volumes: "PortableVolumeList", capacities: "ConfigMapList"}, testPool("a"), testPool("b"), capacityMap("a", "b"))
	pl := plugin{store{client}}
	ctx := t.Context()
	var wg sync.WaitGroup
	winners := make(chan string, 2)
	for _, node := range []string{"a", "b"} {
		wg.Go(func() {
			cs := framework.NewCycleState()
			cs.Write(pluginName, &plan{budget: testBudget(), requests: []*volume{testVolume()}, pools: []object{*testPool(node)}})
			pod := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: node, UID: types.UID(node)}}
			if st := pl.Reserve(ctx, cs, pod, node); st.IsSuccess() {
				winners <- node
			}
		})
	}
	wg.Wait()
	close(winners)
	if len(winners) != 1 {
		t.Fatalf("expected one successful Create, got %d", len(winners))
	}
	winner := <-winners
	v, e := pl.load(ctx, "pvc-aaa")
	if e != nil || v.State.Placement.Node != winner || len(v.State.Reservations) != 1 {
		t.Fatal(v, e)
	}
	p := plan{budget: testBudget(), requests: []*volume{v}, pools: []object{*testPool("a"), *testPool("b")}}
	for _, n := range []string{"a", "b"} {
		if _, _, e = p.choose(n); (e == nil) != (n == winner) {
			t.Fatalf("retry on %s: %v", n, e)
		}
	}
}
func TestRecoveryPolicy(t *testing.T) {
	v := testVolume()
	v.State = state{Phase: "Attached", Placement: copyInfo{Epoch: 3, Node: "a"}, Staged: true, Backup: strings.Repeat("f", 64)}
	v.observeHealth(false, 100)
	if v.observeHealth(false, 800) || v.State.allows("a") || v.State.Phase != "Attached" {
		t.Fatal("Strict lost writer")
	}
	v.Spec.Policy.Reattach = "Optimistic"
	v.observeHealth(true, 801)
	v.observeHealth(false, 900)
	for now := int64(910); now < 1500; now += 10 {
		v.observeHealth(false, now)
	}
	if v.observeHealth(false, 1499) || v.State.Phase != "Attached" {
		t.Fatal("timeout ignored")
	}
	if !v.observeHealth(false, 1500) {
		t.Fatal("timeout ignored")
	}
	v.State.revoke()
	if v.State.Phase != "Detached" || len(v.State.Quarantine) != 1 || v.State.Placement.Epoch != 3 || v.State.Staged || len(v.State.Cache) != 0 {
		t.Fatal(v.State)
	}
	v.State.Phase = "Attached"
	v.State.Backup = ""
	v.observeHealth(false, 1600)
	for now := int64(1610); now <= 3000; now += 10 {
		if v.observeHealth(false, now) {
			t.Fatal("missing snapshot allowed recovery")
		}
	}
	if v.State.Phase == "Detached" {
		t.Fatal("empty replacement would lose data")
	}
}
func TestCSIRejectsMisplacementAndActiveDetach(t *testing.T) {
	v := testVolume()

	v.State = state{Phase: "Attached", Staged: true, Placement: copyInfo{Node: "a", UID: "a", Pool: "a", Epoch: 4}}
	p := testPool("a")
	p.SetAnnotations(map[string]string{pathKey(v): relative(v)})
	p.SetFinalizers([]string{group + "/consumer-" + v.Name})
	s := server{store: store{fake.NewSimpleDynamicClient(runtime.NewScheme(), p)}}
	ctx := context.Background()

	if err := s.save(ctx, v); err != nil {
		t.Fatal(err)
	}
	cap := &csi.VolumeCapability{AccessType: &csi.VolumeCapability_Mount{Mount: &csi.VolumeCapability_MountVolume{}}, AccessMode: &csi.VolumeCapability_AccessMode{Mode: csi.VolumeCapability_AccessMode_SINGLE_NODE_WRITER}}
	req := &csi.ControllerPublishVolumeRequest{NodeId: "b", VolumeId: v.Name, VolumeCapability: cap}
	if _, err := s.ControllerPublishVolume(ctx, req); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	req.NodeId = "a"
	if out, err := s.ControllerPublishVolume(ctx, req); err != nil || out.PublishContext["generation"] != "4" {
		t.Fatal(out, err)
	}
	if _, err := s.ControllerUnpublishVolume(ctx, &csi.ControllerUnpublishVolumeRequest{NodeId: "a", VolumeId: v.Name}); status.Code(err) != codes.Aborted {
		t.Fatal(err)
	}
}
func TestResticRoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("filesystem repository")
	}
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("install restic 0.18.1")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	dir := t.TempDir()
	r := repository{env: []string{"RESTIC_REPOSITORY=" + filepath.Join(dir, "repo"), "RESTIC_PASSWORD=round-trip-only"}}
	if _, err := r.run(ctx, "", "init"); err != nil {
		t.Fatal(err)
	}
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	for _, d := range []string{src, dst} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range map[string]string{src + "/file": "recover me", dst + "/obsolete": "stale"} {
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if r.verify(ctx) == nil {
		t.Fatal("wrong repository accepted")
	}
	cfg, e := r.run(ctx, "", "cat", "config")
	if e != nil {
		t.Fatal(e)
	}
	var pin struct{ ID string }
	if e = json.Unmarshal(cfg, &pin); e != nil {
		t.Fatal(e)
	}
	r.pin = pin.ID
	v := testVolume()
	v.Spec.RepositoryID = r.pin
	id, err := r.backup(ctx, src, v)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.restore(ctx, dst, id); err != nil {
		t.Fatal(err)
	}
	// A process may restart after restore but before placement publication.
	if !restoreFits(dst, 1<<60) || restoreFits(t.TempDir(), 1<<60) {
		t.Fatal("resume double-counted allocated data")
	}
	if err = r.restore(ctx, dst, id); err != nil {
		t.Fatal(err)
	}
	b, e := os.ReadFile(dst + "/file")
	if e != nil || string(b) != "recover me" {
		t.Fatal(string(b), e)
	}
	if _, e = os.Stat(dst + "/obsolete"); !os.IsNotExist(e) {
		t.Fatal("stale cache entry survived")
	}
	if e = r.proveReadable(ctx, id); e != nil {
		t.Fatal(e)
	}
	v.State.Backup = id
	if r.forget(ctx, v, id) == nil {
		t.Fatal("forgot authoritative snapshot")
	}
	v.State.Backup = ""
	v.Spec.UID = "another"
	if r.forget(ctx, v, id) == nil {
		t.Fatal("forgot foreign snapshot")
	}
	v.Spec.UID = "aaa"
	if e = r.forget(ctx, v, id); e != nil {
		t.Fatal(e)
	}
	if e = r.forget(ctx, v, id); e != nil {
		t.Fatal(e)
	}
	if e = r.proveReadable(ctx, id); e == nil {
		t.Fatal("missing snapshot accepted")
	}
	if r.restore(ctx, dst, "latest") == nil {
		t.Fatal("unverified restore")
	}
}

func TestCancelledAttachAndGracePeriod(t *testing.T) {
	ctx := t.Context()
	n := &object{Object: fields{"apiVersion": "v1", "kind": "Node", "metadata": fields{"name": "a"}, "status": fields{"conditions": []any{fields{"type": "Ready", "status": "True"}}}}}
	api := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		volumes: "PortableVolumeList", res("storage.k8s.io", "volumeattachments"): "VolumeAttachmentList",
	}, n)
	s := store{api}
	v := testVolume()
	v.Spec.Policy.Delay = "5m"
	v.State.Phase = "Attached"
	v.State.Placement = copyInfo{Node: "a", Epoch: 1}
	if err := s.save(ctx, v); err != nil {
		t.Fatal(err)
	}
	// The dynamic fake does not assign versions on creation.
	v.ResourceVersion = "1"
	for _, tc := range []struct {
		now   int64
		phase string
	}{{100, "Idle"}, {399, "Idle"}, {400, "Detaching"}} {
		if err := s.control(ctx, v, tc.now); err != nil || v.State.Phase != tc.phase {
			t.Fatal(err, v.State)
		}
	}
	if v.State.allows("b") || v.State.allows("a") {
		t.Fatal("writer authorized during final backup")
	}
}
