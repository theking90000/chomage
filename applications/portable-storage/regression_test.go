package main

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
)

func testStore(t *testing.T, v *volume, objects ...runtime.Object) store {
	t.Helper()
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		volumes: "PortableVolumeList", pools: "StoragePoolList", res("storage.k8s.io", "volumeattachments"): "VolumeAttachmentList",
	}, objects...)
	s := store{client}
	if err := s.save(t.Context(), v); err != nil {
		t.Fatal(err)
	}
	v.ResourceVersion = "1" // fake does not assign versions
	return s
}

func TestAbandonedPreparation(t *testing.T) {
	v := testVolume()
	v.State = state{Phase: "Attaching", Reason: "TransferFailed", Placement: copyInfo{Node: "a", Epoch: 2}, Backup: strings.Repeat("a", 64), Reservations: map[string]reservation{"gone": {Pod: "gone"}}}
	s := testStore(t, v)
	if err := s.control(t.Context(), v, 100); err != nil {
		t.Fatal(err)
	}
	if v.State.allows("b") {
		t.Fatal("missing attachment barrier")
	}
	if err := s.control(t.Context(), v, 101); err != nil {
		t.Fatal(err)
	}
	if !v.State.allows("b") || v.State.Backup == "" || v.State.Placement.Epoch != 2 || len(v.State.Cache) != 1 {
		t.Fatal(v.State)
	}
}

func TestFailureWindowNeedsContinuousEvidence(t *testing.T) {
	v := testVolume()
	v.State = state{Phase: "Attached", Placement: copyInfo{Node: "a", Epoch: 1}, Backup: strings.Repeat("f", 64)}
	v.Spec.Policy.Reattach = "Optimistic"
	v.observeHealth(false, 100)
	v.observeHealth(false, 900)
	if v.State.Lost != 900 || v.State.Phase != "Attached" {
		t.Fatal("blind interval authorized recovery", v.State)
	}
	n := &object{Object: fields{"apiVersion": "v1", "kind": "Node", "metadata": fields{"name": "a", "uid": "a"}, "status": fields{"conditions": []any{fields{"type": "Ready", "status": "False", "lastTransitionTime": "2026-01-01T00:00:00Z"}}}}}
	v.State.FailureID = "different transition"
	s := testStore(t, v, n)
	if err := s.control(t.Context(), v, 905); err != nil || v.State.Lost != 905 {
		t.Fatal("new outage inherited elapsed time", v.State, err)
	}
}

func TestIndependentVolumeWorkers(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered := make(chan string, 3)
	release := make(chan struct{})
	q := startWorkers(ctx, 2, func(ctx context.Context, id string) {
		entered <- id
		if id == "long" {
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
	})
	defer q.ShutDown()
	next := func(want string) {
		t.Helper()
		select {
		case id := <-entered:
			if id != want {
				t.Fatal("unexpected concurrent operation", id)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("blocked", want)
		}
	}
	q.Add("long")
	next("long")
	q.Add("long")
	q.Add("short")
	next("short")
	close(release)
	next("long")
}

func TestCacheRetirementWhileAttachedElsewhere(t *testing.T) {
	v := testVolume()
	v.State = state{Phase: "Attached", Placement: copyInfo{Node: "b", UID: "b", Pool: "b", Epoch: 2}, Backup: strings.Repeat("f", 64),
		Cache: []copyInfo{{Node: "a", UID: "a", Pool: "a", Epoch: 1, Until: 100}}}
	a, b := testPool("a"), testPool("b")
	for _, p := range []*object{a, b} {
		p.SetAnnotations(map[string]string{pathKey(v): relative(v), bytesPrefix + v.Name: "1"})
		p.SetFinalizers([]string{group + "/consumer-" + v.Name})
	}
	s := server{node: "a", store: testStore(t, v, a, b)}
	// A missing repository must prevent eviction, including during drain.
	ctx := t.Context()
	if _, err := s.evict(ctx, v, 101, func(c copyInfo) error { t.Fatal("deleted without recovery proof"); return os.ErrNotExist }); err != nil {
		t.Fatal(err)
	}
	v, err := s.load(ctx, v.Name)
	if err != nil || len(v.State.Cache) != 1 || !v.State.Cache[0].Blocked {
		t.Fatal(v, err)
	}
	// After verified removal on A, only A's hold can be released.
	if err = s.retireCache(ctx, v, 0); err != nil {
		t.Fatal(err)
	}
	v, err = s.load(ctx, v.Name)
	if err != nil || len(v.State.Cache) != 0 || !v.State.NeedsRelease || v.State.Placement.Node != "b" {
		t.Fatal(v, err)
	}
	if err := s.control(ctx, v, 102); err != nil {
		t.Fatal(err)
	}
	for _, node := range []string{"a", "b"} {
		p, err := s.get(ctx, pools, node)
		if err != nil {
			t.Fatal(err)
		}
		if (len(p.GetFinalizers()) > 0) != (node == "b") {
			t.Fatal("wrong pool released", node)
		}
	}
}
func TestMissingMountIntent(t *testing.T) {
	v := testVolume()
	v.State = state{Phase: "Attached", Placement: copyInfo{Node: "a", Epoch: 1}, Staged: true,
		StagePath: "/var/lib/kubelet/plugins/kubernetes.io/csi/test-unpublished/globalmount",
		Mounts:    map[string]string{"/var/lib/kubelet/pods/test-unpublished/mount": "uid"}}
	s := server{node: "a", store: testStore(t, v)}
	if changed, err := s.repairMounts(t.Context(), v); err != nil || !changed || v.State.Staged || len(v.State.Mounts) > 0 {
		t.Fatal(v.State, err)
	}
	v.State.Staged = true
	v.State.StagePath = "/unexpected"
	if _, err := s.repairMounts(t.Context(), v); err == nil || !v.State.Staged {
		t.Fatal("invalid observation cleared a hold")
	}
}
func TestOptimisticCleanupMatchesOnlyRevokedGeneration(t *testing.T) {
	v := testVolume()
	v.State.Quarantine = []copyInfo{{Node: "a", Epoch: 3}}
	v.State.StalePods = map[string]reservation{"old": {Pod: "writer"}}
	pod := &object{Object: fields{"apiVersion": "v1", "kind": "Pod", "metadata": fields{"name": "writer", "namespace": "test", "uid": "old"}}}
	attachment := func(name, epoch string) *object {
		return &object{Object: fields{
			"apiVersion": "storage.k8s.io/v1", "kind": "VolumeAttachment", "metadata": fields{"name": name, "uid": name, "resourceVersion": "1"},
			"spec":   fields{"attacher": driver, "nodeName": "a", "source": fields{"persistentVolumeName": v.Name}},
			"status": fields{"attachmentMetadata": fields{"generation": epoch}},
		}}
	}
	s := testStore(t, v, pod, attachment("obsolete", "3"), attachment("unverified", "4"))
	ctx := t.Context()
	if _, err := s.recoverPlacement(ctx, v); err != nil {
		t.Fatal(err)
	}
	va := res("storage.k8s.io", "volumeattachments")
	if _, err := s.get(ctx, va, "obsolete"); !apierrors.IsNotFound(err) {
		t.Fatal("obsolete attachment survived", err)
	}
	if _, err := s.get(ctx, va, "unverified"); err != nil {
		t.Fatal("foreign generation removed", err)
	}
	if v.State.allows("b") || len(v.State.StalePods) != 1 || !slices.Contains(v.State.Blockers, "VolumeAttachment/unverified") {
		t.Fatal(v.State)
	}
	if err := s.client.Resource(pods).Namespace("test").Delete(ctx, "writer", meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := s.client.Resource(va).Delete(ctx, "unverified", meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.recoverPlacement(ctx, v); err != nil || !v.State.allows("b") {
		t.Fatal(err, v.State)
	}
}

func TestReservedOutage(t *testing.T) {
	v := testVolume()
	v.State = state{Phase: "Reserved", Placement: copyInfo{Node: "a", UID: "a", Epoch: 2}, Reservations: map[string]reservation{"writer": {Pod: "old", Expires: 90}}}
	v.Spec.Policy.Reattach = "Optimistic"
	v.Spec.Policy.Timeout = "10s"
	pod := &object{Object: fields{"apiVersion": "v1", "kind": "Pod", "metadata": fields{"name": "old", "namespace": v.Spec.Namespace, "uid": "writer"}, "spec": fields{"nodeName": "a"}, "status": fields{"phase": "Pending"}}}
	s := testStore(t, v, pod)
	if err := s.control(t.Context(), v, 100); err != nil {
		t.Fatal(err)
	}
	if err := s.control(t.Context(), v, 105); err != nil {
		t.Fatal(err)
	}
	if v.State.Lost != 100 || v.State.allows("b") {
		t.Fatal("premature recovery", v.State)
	}
	if e := s.control(t.Context(), v, 110); e != nil {
		t.Fatal(e)
	}
	if len(v.State.Quarantine) != 0 || !v.State.allows("b") {
		t.Fatalf("still %s lost=%d, reservations=%v", v.State.Phase, v.State.Lost, v.State.Reservations)
	}
}

func TestAbandonedPoolAfterRapidReallocation(t *testing.T) {
	v := testVolume()
	v.State = state{Phase: "Reserved", Placement: copyInfo{Node: "a", Pool: "a", UID: "a", Epoch: 1}}
	p := testPool("a")
	s := testStore(t, v, p, testPool("b"))
	ctx := t.Context()
	if e := s.hold(ctx, v); e != nil {
		t.Fatal(e)
	}
	if e := s.control(ctx, v, 100); e != nil {
		t.Fatal(e)
	}
	if !v.State.allows("b") {
		t.Fatal("not eligible")
	}
	v.State.Phase = "Reserved"
	v.State.Placement = copyInfo{Node: "b", Pool: "b", UID: "b", Epoch: 2}
	if e := s.save(ctx, v); e != nil {
		t.Fatal(e)
	}
	if e := s.hold(ctx, v); e != nil {
		t.Fatal(e)
	}
	// Reload after the scheduler takes B before the controller's next pass.
	v, err := s.load(ctx, v.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.control(ctx, v, 105); err != nil {
		t.Fatal(err)
	}
	old, e := s.get(ctx, pools, "a")
	if e != nil {
		t.Fatal(e)
	}
	if len(old.GetFinalizers()) > 0 || len(old.GetAnnotations()) > 0 {
		t.Fatal("old pool retained", old.GetFinalizers(), old.GetAnnotations())
	}
	current, err := s.get(ctx, pools, "b")
	if err != nil || current.GetAnnotations()[pathKey(v)] != relative(v) {
		t.Fatal("lost new hold", err)
	}
}

func TestOptimisticRequiresReadableSnapshot(t *testing.T) {
	ctx := t.Context()
	v := testVolume()
	v.State = state{Phase: "Attached", Placement: copyInfo{Node: "a", UID: "a", Epoch: 1}, Staged: true, Backup: strings.Repeat("b", 64)}
	v.Spec.Policy.Backup.Repository = "repo"
	v.Spec.Policy.Reattach = "Optimistic"
	v.Spec.Policy.Timeout = "10s"
	s := testStore(t, v)
	blocked := func(now int64) {
		t.Helper()
		if err := s.control(ctx, v, now); err != nil {
			t.Fatal(err)
		}
		if v.State.Phase != "Attached" || !v.State.Staged || len(v.State.Quarantine) != 0 || v.State.allows("b") {
			t.Fatal("revoked without a readable snapshot", v.State)
		}
	}
	blocked(100)
	blocked(110) // Repository absent.
	repo := &object{Object: fields{"apiVersion": "backup.chomage.dev/v1", "kind": "BackupRepository", "metadata": fields{"name": "repo", "uid": "one", "generation": int64(1)}, "spec": fields{"url": "s3:https://example.org/bucket", "credentialRef": fields{"name": "bucket"}}, "status": fields{"repositoryID": v.Spec.RepositoryID, "conditions": []any{fields{"type": "Ready", "status": "True", "observedGeneration": int64(1)}}}}}
	if _, err := s.client.Resource(repositories).Create(ctx, repo, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	creds := base64.StdEncoding.EncodeToString([]byte(`{"RESTIC_PASSWORD":"test","AWS_ACCESS_KEY_ID":"test","AWS_SECRET_ACCESS_KEY":"test"}`))
	secret := &object{Object: fields{"apiVersion": "v1", "kind": "Secret", "metadata": fields{"name": "repository-one", "namespace": namespace, "annotations": fields{"credentials.chomage.dev/repository": "bucket"}}, "data": fields{"repository": creds}}}
	secret.SetOwnerReferences([]meta.OwnerReference{{UID: repo.GetUID(), Controller: new(true)}})
	if _, err := s.client.Resource(res("", "secrets")).Namespace(namespace).Create(ctx, secret, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	script := `#!/bin/sh
case "$*" in
 *"cat config") echo '{"id":"` + v.Spec.RepositoryID + `"}';;
 *"dump ` + v.State.Backup + ` /") test -f "$0.readable";;
 *) exit 1;;
esac`
	bin := filepath.Join(dir, "restic")
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	blocked(115) // Ready repository but missing or unreadable snapshot.
	if err := os.WriteFile(bin+".readable", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.control(ctx, v, 120); err != nil {
		t.Fatal(err)
	}
	if v.State.Phase != "Detached" || len(v.State.Quarantine) != 1 {
		t.Fatal(v.State)
	}
	// A relocation reserved on a new node also has prior data to protect.
	v.State = state{Phase: "Reserved", Placement: copyInfo{Node: "b", UID: "b", Epoch: 2}, Backup: v.State.Backup, Reservations: map[string]reservation{"next": {Pod: "next"}}}
	if err := s.save(ctx, v); err != nil {
		t.Fatal(err)
	}
	if err := s.advance(ctx, v, 130); err != nil {
		t.Fatal(err)
	}
	if err := s.advance(ctx, v, 140); err != nil {
		t.Fatal(err)
	}
	if !v.State.allows("c") || len(v.State.Quarantine) != 0 {
		t.Fatal(v.State)
	}
}
