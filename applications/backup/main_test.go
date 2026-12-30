package main

import (
	"encoding/json"
	"strings"
	"testing"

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
	create(backups, request("Backup", "copy", fields{"repository": "primary", "source": "photos"}))
	pass()
	secret := get(secrets, "repository-primary")
	if secret.GetAnnotations()[annotation] != "cred" || !meta.IsControlledBy(secret, repo) || secret.Object["data"] != nil {
		t.Fatal(secret)
	}
	secret.Object["data"] = fields{"repository": "e30="}
	update(secrets, secret)
	pass()
	check := get(jobs, field(get(repos, "primary"), "status", "jobName"))
	finish(check, report{Reason: "Completed"}, false)
	pv := availablePV()
	pv.Object["status"] = fields{"phase": "Bound"}
	pv.Object["spec"].(fields)["claimRef"] = fields{"name": "library", "namespace": "test", "uid": "library"}
	if _, err := client.Resource(pvs).Create(ctx, pv, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	pvc := request("PersistentVolumeClaim", "library", fields{"volumeName": "photos"})
	pvc.SetAPIVersion("v1")
	pvc.Object["status"] = fields{"phase": "Bound"}
	create(volumes, pvc)
	pass()
	job := get(jobs, "backup-copy")
	spec := job.Object["spec"].(fields)["template"].(fields)["spec"].(fields)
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
	destination := request("PersistentVolumeClaim", "recovered", fields{})
	destination.SetAPIVersion("v1")
	create(volumes, destination)
	create(restores, request("Restore", "recover", fields{"repository": "primary", "snapshot": snap, "destination": "recovered"}))
	pass()
	restore := get(jobs, "backup-recover")
	spec = restore.Object["spec"].(fields)["template"].(fields)["spec"].(fields)
	target := spec["volumes"].([]any)[2].(fields)["persistentVolumeClaim"].(fields)
	if target["readOnly"] == true || target["claimName"] != "recovered" {
		t.Fatal(target)
	}
	finish(restore, report{Reason: "Completed", Snapshot: snap, BytesProcessed: 125, FilesProcessed: 2}, false)
	// Simulate UID assignment by the API server.
	operation := get(restores, "recover")
	operation.Object["status"].(fields)["jobUID"] = string(restore.GetUID())
	update(restores, operation)
	pass()
	result := get(restores, "recover").Object["status"].(fields)
	if result["phase"] != "Succeeded" || result["snapshot"] != snap || result["filesProcessed"] != int64(2) {
		t.Fatal(result)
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
	client := fake.NewSimpleDynamicClient(runtime.NewScheme(), pvc, pod)
	c := reconciler{client, "test", "image"}
	if reason, err := c.checkDestination(t.Context(), "photos"); reason != "DestinationInUse" || err != nil {
		t.Fatal(reason, err)
	}
}
