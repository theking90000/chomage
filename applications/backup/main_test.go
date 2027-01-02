package main

import (
	"encoding/json"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic/fake"
)

func request(kind, name string, spec fields) *object {
	return &object{Object: fields{"apiVersion": "backup.chomage.dev/v1", "kind": kind, "metadata": fields{"name": name, "namespace": "test", "uid": name}, "spec": spec}}
}

func TestLifecycle(t *testing.T) {
	ctx := t.Context()
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[resource]string{repos: "BackupRepositoryList", backups: "BackupList", restores: "RestoreList", pods: "PodList", jobs: "JobList"})
	c := reconciler{client, "test", "test-image"}
	create := func(r resource, o *object) {
		t.Helper()
		if _, err := c.api(r).Create(ctx, o, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	get := func(r resource, name string) *object {
		t.Helper()
		o, err := c.api(r).Get(ctx, name, meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	pass := func() {
		t.Helper()
		if _, err := c.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
	}
	update := func(r resource, o *object) {
		if _, err := c.api(r).Update(ctx, o, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	finish := func(job *object, result report, failed bool) {
		job.SetUID(types.UID(job.GetName()))
		cond, code := "Complete", int64(0)
		if failed {
			cond, code = "Failed", 1
		}
		job.Object["status"] = fields{"startTime": "2026-01-01T10:00:00Z", "conditions": []any{fields{"type": cond, "status": "True", "lastTransitionTime": "2026-01-01T10:00:15Z"}}}
		update(jobs, job)
		payload, _ := json.Marshal(result)
		pod := request("Pod", job.GetName(), fields{})
		pod.SetAPIVersion("v1")
		pod.SetOwnerReferences([]meta.OwnerReference{owner(job)})
		pod.SetLabels(map[string]string{"batch.kubernetes.io/job-name": job.GetName()})
		pod.Object["status"] = fields{"containerStatuses": []any{fields{"name": "restic", "state": fields{"terminated": fields{"exitCode": code, "message": string(payload)}}}}}
		create(pods, pod)
	}
	repo := request("BackupRepository", "primary", fields{"url": "s3:https://example.org/b", "credentialRef": fields{"name": "cred"}})
	repo.SetNamespace("")
	create(repos, repo)
	pass()
	secret := get(secrets, "repository-primary")
	if secret.GetAnnotations()[annotation] != "cred" || !meta.IsControlledBy(secret, repo) || secret.Object["data"] != nil {
		t.Fatal(secret)
	}
	secret.Object["data"] = fields{"repository": "e30="}
	update(secrets, secret)
	pass()
	check := probeJob(t, c, repo)
	finish(check, report{Reason: "Completed", RepositoryID: testID}, false)
	pvc := request("PersistentVolumeClaim", "library", fields{"volumeName": "photos"})
	pvc.SetUID("library-original")
	pvc.SetAPIVersion("v1")
	pvc.Object["status"] = fields{"phase": "Bound"}
	create(volumes, pvc)
	create(backups, request("Backup", "copy", fields{"repository": "primary", "source": "library"}))
	pass()
	job := get(jobs, "backup-copy")
	spec := job.Object["spec"].(fields)["template"].(fields)["spec"].(fields)
	worker := spec["containers"].([]any)[0].(fields)
	requests := worker["resources"].(fields)["requests"].(fields)
	if requests["cpu"] != "50m" || requests["memory"] != "128Mi" {
		t.Fatalf("unexpected worker requests: %v", requests)
	}
	var identity string
	for _, v := range worker["env"].([]any) {
		if v.(fields)["name"] == "BACKUP_VOLUME" {
			identity = v.(fields)["value"].(string)
		}
	}
	if job.GetAnnotations()[sourceUID] != "library-original" || identity != "test/library" {
		t.Fatal(identity)
	}
	source := spec["volumes"].([]any)[2].(fields)["persistentVolumeClaim"].(fields)
	if source["readOnly"] != true || source["claimName"] != "library" || spec["automountServiceAccountToken"] != false {
		t.Fatal(job)
	}
	snap := strings.Repeat("a", 64)
	finish(job, report{Reason: "IncompleteSnapshot", Snapshot: snap, BytesProcessed: 125, ExitCode: 3, Warnings: []string{"Unreadable files"}}, true)
	o := get(backups, "copy")
	delete(o.Object, "status") // Controller restart after Job creation, before status write.
	update(backups, o)
	pass()
	s := get(backups, "copy").Object["status"].(fields)
	if s["phase"] != "Failed" || s["reason"] != "IncompleteSnapshot" || s["resticExitCode"] != int64(3) || s["durationSeconds"] != int64(15) || s["bytesProcessed"] != int64(125) || s["warnings"] == nil {
		t.Fatal(s)
	}
	if err := c.api(jobs).Delete(ctx, job.GetName(), meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	create(backups, request("Backup", "scheduled", fields{"repository": "primary", "source": "library", "retention": fields{"daily": int64(7)}}))
	pass()
	scheduled := get(jobs, "backup-scheduled")
	data, _ := json.Marshal(scheduled.Object["spec"])
	if !strings.Contains(string(data), "BACKUP_OPTIONS") || !strings.Contains(string(data), "daily") {
		t.Fatal(string(data))
	}
	finish(scheduled, report{Reason: "Completed", Snapshot: snap, Retention: &retentionResult{Phase: "Failed", Reason: "RepositoryLocked", ExitCode: new(11)}}, false)
	// The fake API assigns the Job UID only in finish. Reobserve it after restart.
	requestAfterRestart := get(backups, "scheduled")
	delete(requestAfterRestart.Object, "status")
	update(backups, requestAfterRestart)
	pass()
	resultStatus := get(backups, "scheduled").Object["status"].(fields)
	retention, _ := resultStatus["retention"].(fields)
	if resultStatus["phase"] != "Succeeded" || resultStatus["snapshot"] != snap || retention["phase"] != "Failed" || retention["reason"] != "RepositoryLocked" || retention["exitCode"] != int64(11) {
		t.Fatal(resultStatus)
	}
	destination := request("PersistentVolumeClaim", "recovered", fields{})
	destination.SetAPIVersion("v1")
	destination.SetUID("claim-uid")
	create(volumes, destination)
	create(restores, request("Restore", "recover", fields{"repository": "primary", "snapshot": snap, "destination": "recovered"}))
	pass()
	restore := get(jobs, restoreJobName("recovered"))
	// The first Job has no Pod yet. A competing request must still wait.
	other := request("Restore", "other", fields{"repository": "primary", "snapshot": strings.Repeat("b", 64), "destination": "recovered"})
	waiting, err := c.observe(ctx, restores, other, nil)
	if err != nil || waiting["reason"] != "DestinationInUse" || waiting["jobUID"] != nil {
		t.Fatal(waiting, err)
	}
	if !meta.IsControlledBy(get(jobs, restore.GetName()), get(restores, "recover")) {
		t.Fatal("competing restore replaced the worker")
	}
	spec = restore.Object["spec"].(fields)["template"].(fields)["spec"].(fields)
	target := spec["volumes"].([]any)[2].(fields)["persistentVolumeClaim"].(fields)
	if target["readOnly"] == true || target["claimName"] != "recovered" {
		t.Fatal(target)
	}
	finish(restore, report{Reason: "Completed", Snapshot: snap, BytesProcessed: 125, FilesProcessed: 2}, false)
	// Recover a worker after restart between Job creation and status update.
	operation := get(restores, "recover")
	delete(operation.Object, "status")
	update(restores, operation)
	pass()
	result := get(restores, "recover").Object["status"].(fields)
	if result["phase"] != "Succeeded" || result["snapshot"] != snap || result["filesProcessed"] != int64(2) {
		t.Fatal(result)
	}
	get(jobs, restore.GetName()) // Persist the report before deleting the Job.
	pass()
	if _, err := c.api(jobs).Get(ctx, restore.GetName(), meta.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("restore worker still present", err)
	}
	if _, reason, err := c.checkDestination(ctx, "recovered"); err != nil || reason != "DestinationInUse" {
		t.Fatal("previous worker Pod still exists", reason, err)
	}
	if err := c.api(pods).Delete(ctx, restore.GetName(), meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	// A later request can acquire the name before the first cleanup rechecks it.
	next, err := c.observe(ctx, restores, other, nil)
	if err != nil || next["jobName"] != restore.GetName() {
		t.Fatal(next, err)
	}
	pass()
	if !meta.IsControlledBy(get(jobs, restore.GetName()), other) || field(get(restores, "recover"), "status", "cleanup") != "Complete" {
		t.Fatal("previous restore interfered with next owner")
	}
	client.ClearActions()
	pass()
	for _, a := range client.Actions() {
		if a.GetVerb() == "create" || a.GetVerb() == "update" {
			t.Fatal(a)
		}
	}
}

func TestOccupiedRestore(t *testing.T) {
	pvc := request("PersistentVolumeClaim", "photos", fields{})
	pvc.SetAPIVersion("v1")
	pod := request("Pod", "writer", fields{"volumes": []any{fields{"persistentVolumeClaim": fields{"claimName": "photos"}}}})
	pod.SetAPIVersion("v1")
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[resource]string{jobs: "JobList", pods: "PodList"}, pvc, pod)
	c := reconciler{client, "test", "image"}
	if _, reason, err := c.checkDestination(t.Context(), "photos"); reason != "DestinationInUse" || err != nil {
		t.Fatal(reason, err)
	}
}

func TestRestoreDestinationRecreated(t *testing.T) {
	ctx := t.Context()
	for _, legacy := range []bool{false, true} {
		client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[resource]string{jobs: "JobList", pods: "PodList"})
		c := reconciler{client, "test", "image"}
		dest := strings.Repeat("a", 60) + ".data"
		first := request("Restore", "first", fields{"destination": dest})
		name := restoreJobName(dest)
		if legacy {
			name = "restore-original"
		}
		job, err := c.newJob(name, first, first, "secret", dest)
		if err != nil {
			t.Fatal(err)
		}
		if !legacy {
			job.SetAnnotations(map[string]string{destinationUID: "original"})
		}
		job.SetUID("worker")
		// The first Job has no Pod yet and the PVC has been recreated by name.
		pvc := request("PersistentVolumeClaim", dest, fields{})
		pvc.SetAPIVersion("v1")
		pvc.SetUID("replacement")
		for r, obj := range map[resource]*object{jobs: job, volumes: pvc, restores: first} {
			if _, err := c.api(r).Create(ctx, obj, meta.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
		}
		if _, reason, err := c.checkDestination(ctx, dest); err != nil || reason != "DestinationInUse" {
			t.Fatal(reason, err)
		}
		if _, err := c.sync(ctx, restores, first); err != nil {
			t.Fatal(err)
		}
		saved, err := c.api(restores).Get(ctx, "first", meta.GetOptions{})
		if err != nil || field(saved, "status", "reason") != "DestinationChanged" || field(saved, "status", "phase") != "Failed" {
			t.Fatal(saved, err)
		}
		if _, err := c.sync(ctx, restores, saved); err != nil {
			t.Fatal(err)
		}
		if uid, reason, err := c.checkDestination(ctx, dest); err != nil || reason != "" || uid != "replacement" {
			t.Fatal(uid, reason, err)
		}
	}
}

func TestExternalTransfersAreNeverScheduledAsPVCJobs(t *testing.T) {
	client := fake.NewSimpleDynamicClient(runtime.NewScheme())
	c := reconciler{client, "test", "test"}
	for _, kind := range []string{"Backup", "Restore"} {
		r := backups
		if kind == "Restore" {
			r = restores
		}
		o := request(kind, "node", fields{"repository": "repo", "externalVolume": fields{"driver": "example.test", "handle": "vol-123"}})
		if _, err := c.sync(t.Context(), r, o); err != nil {
			t.Fatal(err)
		}
	}
	if len(client.Actions()) > 0 {
		t.Fatal("unexpected controller action", client.Actions())
	}
}
