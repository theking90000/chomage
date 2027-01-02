package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"k8s.io/apimachinery/pkg/util/yaml"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/container-storage-interface/spec/lib/go/csi"
	"github.com/theking90000/chomage/applications/backup/restic"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
)

func TestAttachmentRemovalBarrier(t *testing.T) {
	v := testVolume()
	v.State = state{Phase: "Idle", Idle: 1, Placement: copyInfo{Node: "a", Epoch: 1}}
	n := &object{Object: fields{"apiVersion": "v1", "kind": "Node", "metadata": fields{"name": "a"}, "status": fields{"conditions": []any{fields{"type": "Ready", "status": "True"}}}}}
	va := &object{Object: fields{"apiVersion": "storage.k8s.io/v1", "kind": "VolumeAttachment", "metadata": fields{"name": "old"}, "spec": fields{"attacher": driver, "nodeName": "a", "source": fields{"persistentVolumeName": v.Name}}}}
	now := meta.Now()
	va.SetDeletionTimestamp(&now)
	s := server{store: testStore(t, v, n, va)}
	ctx := t.Context()
	if err := s.control(ctx, v, 500); err != nil || v.State.Phase != "Idle" {
		t.Fatal("released with old VA", err, v.State)
	}
	req := &csi.ControllerUnpublishVolumeRequest{NodeId: "a", VolumeId: v.Name}
	if _, err := s.ControllerUnpublishVolume(ctx, req); err != nil {
		t.Fatal(err)
	}
	if err := s.client.Resource(res("storage.k8s.io", "volumeattachments")).Delete(ctx, "old", meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := s.control(ctx, v, 501); err != nil || v.State.Phase != "Detaching" {
		t.Fatal(err, v.State)
	}
	v.State.Phase = "Reserved"
	v.State.Placement.Epoch++
	if err := s.save(ctx, v); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ControllerUnpublishVolume(ctx, req); err != nil {
		t.Fatal("old callback held up next generation", err)
	}
	current, err := s.load(ctx, v.Name)
	if err != nil || current.State.Phase != "Reserved" {
		t.Fatal(current, err)
	}
}

func TestDrainAfterDeselect(t *testing.T) {
	v := testVolume()
	p := testPool("a")
	p.SetAnnotations(map[string]string{pathKey(v): relative(v)})
	p.SetFinalizers([]string{group + "/consumer-" + v.Name})
	p.SetLabels(nil)
	x := copyInfo{Node: "a", Pool: "a", UID: "a", Epoch: 2}
	if eligible(p, v, "a") {
		t.Fatal("new allocation allowed")
	}
	if root, err := existingRoot(p, v, x, "a"); err != nil || root != "/var/mnt/a" {
		t.Fatal(root, err)
	}
	p.SetUID("replaced")
	if _, err := existingRoot(p, v, x, "a"); err == nil {
		t.Fatal("accepted a replacement pool")
	}
}

func TestCopiesAndSharedFilesystem(t *testing.T) {
	v := testVolume()
	pool := testPool("a")
	v.State.Backup = strings.Repeat("a", 64)
	old := copyInfo{Node: "a", Pool: "a", UID: "a", Epoch: 1}
	v.State.Quarantine = []copyInfo{old}
	p := plan{requests: []*volume{v}, pools: []object{*pool}, now: 100, budget: testBudget()}
	if _, _, err := p.choose("a"); err == nil {
		t.Fatal("two 6Gi generations accepted on 10Gi pool")
	}
	v.State.Quarantine = nil
	old.Snapshot = v.State.Backup
	old.Until = 200
	v.State.Cache = []copyInfo{old}
	if _, score, e := p.choose("a"); e != nil || score != 100 {
		t.Fatal("exact reuse charged twice", e)
	}
	p.now = 201
	if _, _, e := p.choose("a"); e == nil {
		t.Fatal("expired cache credited")
	}
	v.State.Cache = nil
	p.budget.samples["a/a"] = sample{1, 1 << 30, 10 << 30, 100}
	if _, _, e := p.choose("a"); e == nil {
		t.Fatal("ignored unrelated disk usage")
	}
	p.budget = testBudget()
	other := testVolume()
	other.Name = "pvc-bbb"
	other.State = state{Phase: "Reserved", Placement: copyInfo{Node: "a", UID: "other"}}
	p.budget.held = []*volume{other}
	p.budget.samples["a/other"] = sample{1, 10 << 30, 10 << 30, 100}
	if _, _, e := p.choose("a"); e == nil {
		t.Fatal("counted bind mounts twice")
	}
	p.budget.samples["a/other"] = sample{2, 10 << 30, 10 << 30, 100}
	if _, _, e := p.choose("a"); e != nil {
		t.Fatal("independent disk blocked", e)
	}
	delete(p.budget.samples, "a/a")
	if _, _, e := p.choose("a"); e == nil {
		t.Fatal("missing sample accepted")
	}
}

func TestConcurrentCapacityReports(t *testing.T) {
	ctx := t.Context()
	s := testStore(t, testVolume(), capacityMap())
	errors := make(chan error, 2)
	for _, node := range []string{"node.a", "node.b"} {
		go func() {
			receiver := server{node: node, store: s}
			errors <- receiver.reportCapacity(ctx, map[string]sample{node: {1, 10, 20, 100}})
		}()
	}
	for range 2 {
		if err := <-errors; err != nil {
			t.Fatal(err)
		}
	}
	b, err := s.inventory(ctx, 130)
	if err != nil || len(b.samples) != 2 {
		t.Fatal(b, err)
	}
	for _, node := range []string{"node.a", "node.b"} {
		if !b.fits(node, node, nil, nil, 130) {
			t.Fatal(node)
		}
	}
}

func TestRecoveryDespiteOldPod(t *testing.T) {
	v := testVolume()
	v.State.Quarantine = []copyInfo{{Node: "a", Epoch: 1}}
	v.State.Blockers = []string{"CheckingPreviousPlacement"}
	v.State.StalePods = map[string]reservation{"old": {Pod: "writer"}}
	pod := &object{Object: fields{"apiVersion": "v1", "kind": "Pod", "metadata": fields{"name": "writer", "namespace": "test", "uid": "old"}}}
	s := testStore(t, v, pod)
	if _, err := s.recoverPlacement(t.Context(), v); err != nil || !v.State.allows("b") || len(v.State.StalePods) != 1 {
		t.Fatal(err, v.State)
	}
}

func TestReplayResultAndBoundedRecords(t *testing.T) {
	ctx := t.Context()
	v := testVolume()
	v.UID = "vol-uid"
	v.Spec.Policy.Backup.Repository = "repo"
	v.Spec.Policy.Backup.Retention = "30d"
	v.State = state{Phase: "Detaching", Placement: copyInfo{Node: "a", Epoch: 4}}
	resources := map[schema.GroupVersionResource]string{volumes: "PortableVolumeList", res("backup.chomage.dev", "backups"): "BackupList", res("backup.chomage.dev", "restores"): "RestoreList"}
	s := store{fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), resources)}
	if e := s.save(ctx, v); e != nil {
		t.Fatal(e)
	}
	op, e := s.begin(ctx, v)
	if e != nil {
		t.Fatal(e)
	}
	v.ResourceVersion = "1"
	v.State.Backup = strings.Repeat("a", 64)
	v.State.Completed = 100
	v.State.Receipt = op.result(restic.Report{Snapshot: v.State.Backup, BytesProcessed: 123})
	v.State.release()
	if e = s.save(ctx, v); e != nil {
		t.Fatal(e)
	}
	// Lose both the worker process and the acknowledgement of its first replay.
	for range 2 {
		fresh, e := s.load(ctx, v.Name)
		if e != nil {
			t.Fatal(e)
		}
		if e = s.control(ctx, fresh, 101); e != nil {
			t.Fatal(e)
		}
		if fresh.State.Receipt != nil {
			t.Fatal("receipt not consumed")
		}
		if e = s.save(ctx, v); e != nil {
			t.Fatal(e)
		}
	}
	o, e := op.api.Get(ctx, op.record.GetName(), meta.GetOptions{})
	if e != nil || str(o, "status", "phase") != "Succeeded" || str(o, "status", "snapshot") != v.State.Backup {
		t.Fatal(o, e)
	}
	if e = op.api.Delete(ctx, op.record.GetName(), meta.DeleteOptions{}); e != nil {
		t.Fatal(e)
	}
	if e = s.control(ctx, v, 102); e != nil || v.State.Receipt != nil {
		t.Fatal("deleted record stalled placement", e)
	}
	if recordExpired(o, v, time.Now().Add(365*24*time.Hour)) {
		t.Fatal("latest backup selected")
	}
	v.State.Backup = strings.Repeat("b", 64)
	if !recordExpired(o, v, time.Now().Add(31*24*time.Hour)) {
		t.Fatal("old snapshot retained")
	}
	o.SetKind("Restore")
	if !recordExpired(o, v, time.Now().Add(8*24*time.Hour)) {
		t.Fatal("old restore retained")
	}
	o.Object["status"].(fields)["phase"] = "Failed"
	if recordExpired(o, v, time.Now().Add(8*24*time.Hour)) || !recordExpired(o, v, time.Now().Add(31*24*time.Hour)) {
		t.Fatal("failure retention")
	}
	for i := range 43200 {
		v.State.Backup = fmt.Sprintf("%064x", i)
		v.State.Receipt = op.result(restic.Report{Snapshot: v.State.Backup})
	}
	data, _ := json.Marshal(v)
	if len(data) > 8192 || strings.Contains(string(data), "\"history\"") {
		t.Fatal("unbounded volume", len(data))
	}
}

func TestRecoveryManifestValidation(t *testing.T) {
	if testing.Short() {
		t.Skip("shell helper")
	}
	tmp := t.TempDir()
	for _, bin := range []string{"python3", "jq", "bash"} {
		if _, e := exec.LookPath(bin); e != nil {
			t.Skip(bin)
		}
	}
	script := `#!/bin/bash
case "$*" in
 *"get pvc"*) echo '{"metadata":{"name":"lib","namespace":"test","uid":"abc"},"status":{"phase":"Pending"},"spec":{"storageClassName":"fast","accessModes":["'"${ACCESS:-ReadWriteOnce}"'"],"volumeMode":"'"${MODE:-Filesystem}"'","resources":{"requests":{"storage":"'"${SIZE:-1Gi}"'"}}}}';;
 *"get portablestorageclass"*) echo '{"metadata":{"uid":"pc"},"status":{"ready":true},"spec":{"backup":{"repository":"repo"}}}';;
 *"get storageclass"*) echo '{"metadata":{"ownerReferences":[{"controller":true,"uid":"pc"}]},"provisioner":"'"${DRIVER:-portable.storage.chomage.dev}"'","parameters":{"class":"fast"},"volumeBindingMode":"WaitForFirstConsumer","reclaimPolicy":"Retain"}';;
 *"get backuprepository"*) echo '{"metadata":{"generation":2},"status":{"repositoryID":"'"$PIN"'","conditions":[{"type":"Ready","observedGeneration":2,"status":"'"${READY:-True}"'"}]}}';;
 "cat config") echo '{"id":"'"$PIN"'"}';;
 "cat snapshot "*) echo '{"tags":["contract='"$(printf '{"bytes":1073741824,"repositoryID":"%s"}' "$PIN"|base64 -w0)"'"]}';;
 *) exit 2;;
esac`
	for _, bin := range []string{"kubectl", "restic"} {
		if err := os.WriteFile(filepath.Join(tmp, bin), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, env := range []string{"SIZE=1024Mi", "SIZE=2Gi", "SIZE=500Mi", "MODE=Block", "ACCESS=ReadWriteMany", "DRIVER=other", "READY=False"} {
		cmd := exec.Command("./recover.sh", "test", "lib", strings.Repeat("a", 64))
		cmd.Env = []string{"PATH=" + tmp + ":" + os.Getenv("PATH"), "PIN=" + strings.Repeat("b", 64), env}
		out, err := cmd.Output()
		if env == "SIZE=1024Mi" {
			if err != nil || !json.Valid(out) {
				t.Fatal(env, err, string(out))
			}
		} else if err == nil || len(out) > 0 {
			t.Fatal("unexpected manifest", env)
		}
	}
}

func TestSharedNodeChart(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm unavailable")
	}
	out, err := exec.Command("helm", "template", "test", "chart", "--set", "image=portable:test").CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	for _, forbidden := range []string{"MutatingAdmissionPolicy", "RECEIVERS", "resources: [clusterroles]", "resources: [roles]", "nodeAffinity:"} {
		if bytes.Contains(out, []byte(forbidden)) {
			t.Fatal(forbidden)
		}
	}
	for _, required := range []string{"kind: MutatingWebhookConfiguration", "path: /route", "targetPort: routing", "secretName: portable-routing", "name: POD_ROUTING"} {
		if !bytes.Contains(out, []byte(required)) {
			t.Fatal("missing", required)
		}
	}
	disabled, err := exec.Command("helm", "template", "test", "chart", "--set", "image=portable:test,namespaceRouting=false").CombinedOutput()
	if err != nil || bytes.Contains(disabled, []byte("portable-routing")) || bytes.Contains(disabled, []byte("POD_ROUTING")) || bytes.Contains(disabled, []byte("MutatingWebhookConfiguration")) {
		t.Fatal("unexpected disabled routing configuration", err)
	}
	var dashboard string
	count := 0
	decoder := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(out), 4096)
	for {
		var o object
		err = decoder.Decode(&o)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if o.GetKind() == "ConfigMap" && o.GetLabels()["grafana.chomage.dev/dashboard"] == "true" && o.GetNamespace() == "chomage-portable" {
			dashboard = str(&o, "data", "portable-storage.json")
		}
		if o.GetKind() == "DaemonSet" {
			count++
			if str(&o, "spec", "template", "spec", "serviceAccountName") != "node" {
				t.Fatal(o.GetName())
			}
		}
	}
	if count != 1 {
		t.Fatal(count)
	}
	if !json.Valid([]byte(dashboard)) {
		t.Fatal("missing or invalid Portable Storage dashboard")
	}
	for _, want := range []string{"chomage-prometheus", "portable_volume_phase", "portable_volume_last_backup_timestamp_seconds", "portable_volume_reservations", "portable_volume_quarantined_copies", "portable_volume_unreachable_since_seconds"} {
		if !strings.Contains(dashboard, want) {
			t.Errorf("portable dashboard missing %s", want)
		}
	}
}

func TestReleaseOneCopy(t *testing.T) {
	v := testVolume()
	v.State.Quarantine = []copyInfo{{Node: "a", UID: "a", Epoch: 1}}
	p := testPool("a")
	p.SetFinalizers([]string{group + "/consumer-" + v.Name})
	p.SetAnnotations(map[string]string{pathKey(v): relative(v), bytesPrefix + v.Name: fmt.Sprint(2 * v.Spec.Bytes)})
	s := testStore(t, v, p)
	if err := s.save(t.Context(), v); err != nil {
		t.Fatal(err)
	}
	if err := s.releaseUnused(t.Context(), v); err != nil {
		t.Fatal(err)
	}
	got, err := s.get(t.Context(), pools, p.GetName())
	if err != nil || got.GetAnnotations()[bytesPrefix+v.Name] != fmt.Sprint(v.Spec.Bytes) || len(got.GetFinalizers()) == 0 {
		t.Fatal(got, err)
	}
}

func TestRecordCollection(t *testing.T) {
	ctx := t.Context()
	v := testVolume()
	v.UID = "vol"
	v.Spec.Policy.Backup.Repository = "repo"
	v.State = state{Phase: "Attaching", Backup: strings.Repeat("a", 64), Placement: copyInfo{Epoch: 1, Node: "a"}}
	resources := map[schema.GroupVersionResource]string{volumes: "PortableVolumeList", res("backup.chomage.dev", "backups"): "BackupList", res("backup.chomage.dev", "restores"): "RestoreList"}
	s := store{fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), resources)}
	if err := s.save(ctx, v); err != nil {
		t.Fatal(err)
	}
	op, err := s.begin(ctx, v)
	if err != nil {
		t.Fatal(err)
	}
	if err = op.finish(ctx, restic.Report{}, nil); err != nil {
		t.Fatal(err)
	}
	other := op.record.DeepCopy()
	other.SetName("unrelated")
	other.SetOwnerReferences(nil)
	other.Object["status"] = fields{"phase": "Succeeded", "completedAt": time.Now().UTC().Format(time.RFC3339)}
	if _, err = op.api.Create(ctx, other, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = s.collect(ctx, time.Now().Add(8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	list, err := op.api.List(ctx, meta.ListOptions{})
	if err != nil || len(list.Items) != 1 || list.Items[0].GetName() != "unrelated" {
		t.Fatal(list, err)
	}
}

func TestCapacityExpiryAndReplacement(t *testing.T) {
	ctx := t.Context()
	s := server{node: "a", store: testStore(t, testVolume(), capacityMap("a", "b"))}
	now := time.Now().Unix()
	if err := s.reportCapacity(ctx, map[string]sample{"replacement": {1, 10, 20, now - 31}}); err != nil {
		t.Fatal(err)
	}
	b, err := s.inventory(ctx, now)
	if err != nil || len(b.samples) != 1 || !b.fits("b", "b", nil, nil, now) {
		t.Fatal(b, err)
	}
}

func TestLastMountDisappears(t *testing.T) {
	ctx := t.Context()
	v := testVolume()
	// Both nodes reported capacity. A now has no mounted pools.
	s := server{node: "a", store: testStore(t, v, capacityMap("a", "b"))}
	if err := s.publishCapacity(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	b, err := s.inventory(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	p := plan{requests: []*volume{v}, pools: []object{*testPool("a"), *testPool("b")}, now: now, budget: b}
	if _, _, err := p.choose("a"); err == nil {
		t.Fatal("missing last mount still eligible")
	}
	if _, _, err := p.choose("b"); err != nil {
		t.Fatal("another node lost its report", err)
	}
}
