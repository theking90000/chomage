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

func TestReceiverGrants(t *testing.T) {
	v := testVolume()
	v.State.Placement.Node = "a"
	v.State.Cache = []copyInfo{{Node: "b"}}
	repo := &object{Object: fields{"metadata": fields{"uid": "first"}, "status": fields{"repositoryID": v.Spec.RepositoryID}}}
	for _, tc := range []struct {
		node             string
		volumes, secrets int
	}{{"a", 1, 1}, {"b", 0, 1}, {"c", 0, 0}} {
		var g grants
		g.add(v, tc.node, repo)
		if len(g.volumes) != tc.volumes || len(g.secrets) != tc.secrets {
			t.Fatal(tc, g)
		}
		if tc.secrets == 0 && len(rules("", "secrets", "get", g.secrets)) != 0 {
			t.Fatal("empty grant must not become wildcard")
		}
	}
	if receiverName("a") != "node-ca978112ca1bbdcafac2" {
		t.Fatal("chart identity mismatch")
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

func TestReceiverChart(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm unavailable")
	}
	out, err := exec.Command("helm", "template", "test", "chart", "--set", "image=portable:test", "--set", "receivers={node-a,node-b}").CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	seen := map[string]bool{}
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
		name := o.GetName()
		seen[o.GetKind()+"/"+name] = true
		if o.GetKind() == "DaemonSet" && str(&o, "spec", "template", "spec", "serviceAccountName") != name {
			t.Fatal("shared node identity", name)
		}
		if name == "chomage:portable:node" || name == "portable-repository" {
			rules, _ := json.Marshal(o.Object["rules"])
			if bytes.Contains(rules, []byte("secrets")) || bytes.Contains(rules, []byte("portablevolumes")) && bytes.Contains(rules, []byte("update")) {
				t.Fatal("broad node grant", string(rules))
			}
		}
	}
	for _, node := range []string{"node-a", "node-b"} {
		for _, kind := range []string{"ServiceAccount", "Role", "ClusterRole", "ConfigMap", "DaemonSet", "RoleBinding", "ClusterRoleBinding"} {
			if !seen[kind+"/"+receiverName(node)] {
				t.Fatal(kind, node)
			}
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

func TestReceiverRevocation(t *testing.T) {
	ctx := t.Context()
	v := testVolume()
	v.Spec.Policy.Backup.Repository = "repo"
	v.State.Placement.Node = "a"
	const rbac = "rbac.authorization.k8s.io"
	name := receiverName("a")
	role := &object{Object: fields{"apiVersion": rbac + "/v1", "kind": "Role", "metadata": fields{"name": name, "namespace": namespace}}}
	cluster := &object{Object: fields{"apiVersion": rbac + "/v1", "kind": "ClusterRole", "metadata": fields{"name": name}}}
	repo := &object{Object: fields{"apiVersion": "backup.chomage.dev/v1", "kind": "BackupRepository", "metadata": fields{"uid": "secret-uid", "name": "repo"}, "status": fields{"repositoryID": v.Spec.RepositoryID}}}
	s := store{fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{repositories: "BackupRepositoryList", volumes: "PortableVolumeList"}, role, cluster, repo)}
	if err := s.save(ctx, v); err != nil {
		t.Fatal(err)
	}
	list, err := s.client.Resource(volumes).List(ctx, meta.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, items := range [][]object{list.Items, nil} {
		if err := s.syncGrants(ctx, "a", items); err != nil {
			t.Fatal(err)
		}
		r, e := s.client.Resource(res(rbac, "roles")).Namespace(namespace).Get(ctx, name, meta.GetOptions{})
		if e != nil {
			t.Fatal(e)
		}
		c, e := s.get(ctx, res(rbac, "clusterroles"), name)
		if e != nil {
			t.Fatal(e)
		}
		for o, id := range map[*object]string{r: "repository-secret-uid", c: v.Name} {
			b, _ := json.Marshal(o.Object["rules"])
			if items == nil && string(b) != "[]" || items != nil && !strings.Contains(string(b), `"resourceNames":["`+id+`"]`) {
				t.Fatal(string(b))
			}
		}
	}
}
