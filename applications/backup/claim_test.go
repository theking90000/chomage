package main

import (
	"slices"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic/fake"
)

func TestClusterWideBackup(t *testing.T) {
	ctx := t.Context()
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[resource]string{repos: "BackupRepositoryList", backups: "BackupList", restores: "RestoreList", pods: "PodList", jobs: "JobList"})
	c := reconciler{client, "chomage-system", "image"}
	repo := request("BackupRepository", "primary", fields{"url": "s3:https://example.org/b", "credentialRef": fields{"name": "cred"}})
	repo.SetNamespace("")
	if _, err := c.api(repos).Create(ctx, repo, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass := func() {
		t.Helper()
		if _, err := c.Reconcile(ctx); err != nil {
			t.Fatal(err)
		}
	}
	deliver := func(ns string) {
		api := client.Resource(secrets).Namespace(ns)
		s, err := api.Get(ctx, "repository-primary", meta.GetOptions{})
		if err != nil || !meta.IsControlledBy(s, repo) || s.GetAnnotations()[annotation] != "cred" {
			t.Fatal(ns, s, err)
		}
		s.Object["data"] = fields{"repository": "e30="}
		if _, err := api.Update(ctx, s, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	pass()
	deliver(c.namespace)
	pass()
	completeProbe(t, c, probeJob(t, c, repo))
	pass()
	for _, ns := range []string{"photos", "files"} {
		pvc := request("PersistentVolumeClaim", "data", fields{"volumeName": ns})
		pvc.SetAPIVersion("v1")
		pvc.SetNamespace(ns)
		pvc.SetUID("original")
		pvc.Object["status"] = fields{"phase": "Bound"}
		if _, err := client.Resource(volumes).Namespace(ns).Create(ctx, pvc, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		o := request("Backup", "copy", fields{"repository": "primary", "source": "data"})
		o.SetNamespace(ns)
		o.SetUID(types.UID(ns) + "-" + pvc.GetUID())
		if _, err := client.Resource(backups).Namespace(ns).Create(ctx, o, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		pass()
		deliver(ns)
		pass()
		job, err := client.Resource(jobs).Namespace(ns).Get(ctx, backupJobName(o), meta.GetOptions{})
		if err != nil || !meta.IsControlledBy(job, o) {
			t.Fatal(ns, err)
		}
		if job.GetNamespace() != ns || job.Object["spec"].(fields)["template"].(fields)["spec"].(fields)["volumes"].([]any)[2].(fields)["persistentVolumeClaim"].(fields)["claimName"] != "data" {
			t.Fatal(job)
		}
	}
	for _, a := range client.Actions() {
		if a.GetResource().Resource == "persistentvolumes" || a.GetVerb() == "delete" || a.GetVerb() == "patch" {
			t.Fatal(a)
		}
	}
	// Reuse the photos PVC from a central Backup namespace.
	api := client.Resource(backups).Namespace("central")
	o := request("Backup", "remote", fields{"repository": "primary", "source": "data", "sourceNamespace": "photos"})
	o.SetNamespace("central")
	if _, err := api.Create(ctx, o, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass() // install finalizer
	pass()
	remote := client.Resource(jobs).Namespace("photos")
	job, err := remote.Get(ctx, backupJobName(o), meta.GetOptions{})
	if err != nil || len(job.GetOwnerReferences()) != 0 || job.GetLabels()[backupLabel] != string(o.GetUID()) {
		t.Fatal(job, err)
	}
	spec := job.Object["spec"].(fields)["template"].(fields)["spec"].(fields)
	if !slices.ContainsFunc(spec["containers"].([]any)[0].(fields)["env"].([]any), func(v any) bool {
		return v.(fields)["name"] == "BACKUP_VOLUME" && v.(fields)["value"] == "photos/data"
	}) {
		t.Fatal(spec)
	}
	o, err = api.Get(ctx, o.GetName(), meta.GetOptions{})
	if err != nil || field(o, "status", "jobName") != job.GetName() || !slices.Contains(o.GetFinalizers(), workerFinalizer) {
		t.Fatal(o, err)
	}
	// Simulate deletion before the Job name was persisted.
	delete(o.Object, "status")
	now := meta.Now()
	o.SetDeletionTimestamp(&now)
	if _, err := api.Update(ctx, o, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass()
	pass()
	if _, err := remote.Get(ctx, job.GetName(), meta.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
	o, err = api.Get(ctx, o.GetName(), meta.GetOptions{})
	if err != nil || slices.Contains(o.GetFinalizers(), workerFinalizer) {
		t.Fatal(o, err)
	}
}

func TestSourceEligibility(t *testing.T) {
	for _, tc := range []struct {
		name, phase, mode, reason string
		deleting                  bool
	}{
		{"missing", "", "", "ClaimMissing", false},
		{"unbound", "Pending", "", "ClaimNotBound", false},
		{"lost", "Lost", "", "ClaimUnavailable", false},
		{"block", "Bound", "Block", "ClaimUnavailable", false},
		{"deleting", "Bound", "", "ClaimUnavailable", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleDynamicClient(runtime.NewScheme())
			c := reconciler{client, "test", "image"}
			pvc := request("PersistentVolumeClaim", "data", fields{"volumeMode": tc.mode, "volumeName": "disk"})
			pvc.SetAPIVersion("v1")
			if tc.name == "missing" {
				pvc.SetNamespace("other")
			}
			if tc.deleting {
				now := meta.Now()
				pvc.SetDeletionTimestamp(&now)
			}
			pvc.Object["status"] = fields{"phase": tc.phase}
			if _, err := client.Resource(volumes).Namespace(pvc.GetNamespace()).Create(t.Context(), pvc, meta.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			o := request("Backup", "copy", fields{"source": "data", "repository": "primary"})
			if _, err := c.api(backups).Create(t.Context(), o, meta.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			client.ClearActions()
			if _, err := c.sync(t.Context(), backups, o); err != nil {
				t.Fatal(err)
			}
			if field(o, "status", "phase") != "Failed" || field(o, "status", "reason") != tc.reason {
				t.Fatal(o)
			}
			for _, a := range client.Actions() {
				if a.GetVerb() == "get" || (a.GetVerb() == "update" && a.GetResource() == backups && a.GetSubresource() == "status") {
					continue
				}
				t.Fatal(a)
			}
		})
	}
}

func TestBackupSourceChanged(t *testing.T) {
	for _, scenario := range []string{"replaced", "deleted", "terminating", "unbound", "missing-annotation"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[resource]string{pods: "PodList"})
			c := reconciler{client, "test", "image"}
			o := request("Backup", "copy", fields{"source": "data", "repository": "primary"})
			job := request("Job", backupJobName(o), fields{})
			job.SetAPIVersion("batch/v1")
			job.SetOwnerReferences([]meta.OwnerReference{owner(o)})
			job.SetAnnotations(map[string]string{sourceUID: "original"})
			if scenario == "missing-annotation" {
				job.SetAnnotations(nil)
			}
			pvc := request("PersistentVolumeClaim", "data", fields{"volumeName": "disk"})
			pvc.SetAPIVersion("v1")
			pvc.SetUID("original")
			pvc.Object["status"] = fields{"phase": "Bound"}
			switch scenario {
			case "replaced":
				pvc.SetUID("replacement")
			case "terminating":
				now := meta.Now()
				pvc.SetDeletionTimestamp(&now)
			case "unbound":
				pvc.Object["status"] = fields{"phase": "Pending"}
			}
			for r, obj := range map[resource]*object{backups: o, jobs: job, volumes: pvc} {
				if r == volumes && scenario == "deleted" {
					continue
				}
				if _, err := c.api(r).Create(ctx, obj, meta.CreateOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			// Recover a Job created before the first status update.
			if _, err := c.sync(ctx, backups, o); err != nil {
				t.Fatal(err)
			}
			saved, err := c.api(backups).Get(ctx, o.GetName(), meta.GetOptions{})
			if err != nil || field(saved, "status", "phase") != "Failed" || field(saved, "status", "reason") != "SourceChanged" {
				t.Fatal(saved, err)
			}
			if live, err := c.findWorker(ctx, saved); err != nil || live != nil {
				t.Fatal(live, err)
			}
			if _, err := c.sync(ctx, backups, saved); err != nil || field(saved, "status", "cleanup") != "Complete" {
				t.Fatal(saved, err)
			}
		})
	}
}

func TestScheduledSourceApproval(t *testing.T) {
	ctx := t.Context()
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[resource]string{pods: "PodList"})
	c := reconciler{client, "test", "image"}
	o := request("Backup", "copy", fields{"source": "data"})
	job := request("Job", backupJobName(o), fields{})
	job.SetAPIVersion("batch/v1")
	job.SetOwnerReferences([]meta.OwnerReference{owner(o)})
	job.SetAnnotations(map[string]string{sourceUID: "original"})
	claim := request("PersistentVolumeClaim", "data", fields{"volumeName": "disk"})
	claim.SetAPIVersion("v1")
	claim.SetUID("original")
	claim.Object["status"] = fields{"phase": "Bound"}
	pod := request("Pod", "worker", fields{})
	pod.SetAPIVersion("v1")
	pod.SetOwnerReferences([]meta.OwnerReference{owner(job)})
	pod.SetLabels(map[string]string{"batch.kubernetes.io/job-name": job.GetName()})
	pod.Object["status"] = fields{"phase": "Pending"}
	for r, obj := range map[resource]*object{volumes: claim, pods: pod} {
		if _, err := c.api(r).Create(ctx, obj, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	observe := func() {
		t.Helper()
		if _, err := c.jobStatus(ctx, o, job, nil); err != nil {
			t.Fatal(err)
		}
	}
	observe()
	if _, err := c.api(secrets).Get(ctx, "backup-copy-source", meta.GetOptions{}); err == nil {
		t.Fatal("approved before scheduling")
	}
	pod.Object["spec"] = fields{"nodeName": "node"}
	if _, err := c.api(pods).Update(ctx, pod, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	observe()
	observe()
	approval, err := c.api(secrets).Get(ctx, "backup-copy-source", meta.GetOptions{})
	if err != nil || !meta.IsControlledBy(approval, job) || field(approval, "data", "podUID") != "d29ya2Vy" {
		t.Fatal(approval, err)
	}
	t.Setenv("OPERATION", "Backup")
	t.Setenv("POD_UID", "different")
	t.Setenv("APPROVED_POD_UID", "worker")
	if r := runWorker(); r.Reason != "SourceChanged" {
		t.Fatal(r)
	}
}
