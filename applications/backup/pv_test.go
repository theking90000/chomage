package main

import (
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic/fake"
)

func availablePV() *object {
	pv := request("PersistentVolume", "photos", fields{
		"accessModes": []any{"ReadWriteOnce"}, "storageClassName": "local",
		"capacity": fields{"storage": "5Gi"}, "persistentVolumeReclaimPolicy": "Retain",
	})
	pv.SetNamespace("")
	pv.SetAPIVersion("v1")
	pv.Object["status"] = fields{"phase": "Available"}
	return pv
}

func TestIneligiblePVFailsWithoutWrites(t *testing.T) {
	for _, tc := range []struct{ reclaim, phase, reason string }{
		{"Delete", "Available", "UnsafeReclaimPolicy"},
		{"Recycle", "Available", "UnsafeReclaimPolicy"},
		{"Retain", "Released", "PVReleased"},
		{"Retain", "Failed", "PVFailed"},
		{"Retain", "Pending", "PVUnavailable"},
		{"Retain", "Available", "PVReserved"},
	} {
		pv := availablePV()
		pv.Object["spec"].(fields)["persistentVolumeReclaimPolicy"] = tc.reclaim
		pv.Object["status"] = fields{"phase": tc.phase}
		if tc.reason == "PVReserved" {
			pv.Object["spec"].(fields)["claimRef"] = fields{"name": "reserved", "namespace": "test"}
		}
		o := request("Backup", "copy", fields{"source": "photos"})
		client := fake.NewSimpleDynamicClient(runtime.NewScheme(), pv)
		c := reconciler{client, "test", "image"}
		_, s, err := c.pvSource(t.Context(), o)
		if err != nil || s["phase"] != "Failed" || s["reason"] != tc.reason || len(client.Actions()) != 1 {
			t.Fatal(tc, s, err, client.Actions())
		}
	}
}

func TestTemporaryClaim(t *testing.T) {
	for _, terminal := range []string{"Succeeded", "Failed", "Rebound", "Cancelled"} {
		t.Run(terminal, func(t *testing.T) {
			ctx := t.Context()
			pv := availablePV()
			o := request("Backup", "copy", fields{"source": "photos"})
			client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[resource]string{pods: "PodList"}, pv, o)
			c := reconciler{client, "test", "image"}
			get := func(r resource, name string) *object {
				t.Helper()
				a := c.api(r)
				if r == pvs {
					a = client.Resource(pvs)
				}
				obj, err := a.Get(ctx, name, meta.GetOptions{})
				if err != nil {
					t.Fatal(err)
				}
				return obj
			}
			updatePV := func() {
				t.Helper()
				if _, err := client.Resource(pvs).Update(ctx, pv, meta.UpdateOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			if _, _, err := c.pvSource(ctx, o); err != nil {
				t.Fatal(err)
			}
			o = get(backups, "copy")
			if !hasCleanup(o) {
				t.Fatal("missing finalizer")
			}
			if _, _, err := c.pvSource(ctx, o); err != nil {
				t.Fatal(err)
			}
			pvc := get(volumes, tempName(o))
			if field(pvc, "spec", "volumeName") != "photos" || field(pvc, "spec", "storageClassName") != "local" || field(pvc, "spec", "resources", "requests", "storage") != "5Gi" || !meta.IsControlledBy(pvc, o) {
				t.Fatal(pvc)
			}
			pvc.SetUID("temporary")
			pvc.Object["status"] = fields{"phase": "Bound"}
			if _, err := c.api(volumes).Update(ctx, pvc, meta.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
			pv.Object["status"] = fields{"phase": "Bound"}
			pv.Object["spec"].(fields)["claimRef"] = fields{"name": pvc.GetName(), "namespace": "test", "uid": "temporary"}
			updatePV()
			// A fresh pass must recover the claim identity after an interrupted create.
			_, s, err := c.pvSource(ctx, o)
			if err != nil || s["temporaryClaimUID"] != "temporary" {
				t.Fatal(s, err)
			}
			o.Object["status"] = s
			if name, state, err := c.pvSource(ctx, o); err != nil || state != nil || name != pvc.GetName() {
				t.Fatal(name, state, err)
			}
			s["phase"] = "Succeeded"
			if terminal == "Failed" {
				s["phase"] = "Failed"
			}
			job := request("Job", tempName(o), fields{})
			job.SetAPIVersion("batch/v1")
			job.SetOwnerReferences([]meta.OwnerReference{owner(o)})
			if _, err := c.api(jobs).Create(ctx, job, meta.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			pod := request("Pod", "worker", fields{})
			pod.SetAPIVersion("v1")
			pod.SetOwnerReferences([]meta.OwnerReference{owner(job)})
			pod.SetLabels(map[string]string{"batch.kubernetes.io/job-name": job.GetName()})
			pod.Object["status"] = fields{"phase": "Succeeded"}
			s["jobUID"] = string(job.GetUID())
			if terminal == "Cancelled" {
				now := meta.Now()
				o.SetDeletionTimestamp(&now)
				s["phase"] = "Running"
				pod.Object["status"] = fields{"phase": "Running"}
			}
			if _, err := c.api(pods).Create(ctx, pod, meta.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			if _, err := c.api(backups).UpdateStatus(ctx, o, meta.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
			pass := func() {
				t.Helper()
				if _, err := c.sync(ctx, backups, get(backups, "copy")); err != nil {
					t.Fatal(err)
				}
			}
			pass()
			if _, err := c.api(jobs).Get(ctx, job.GetName(), meta.GetOptions{}); !apierrors.IsNotFound(err) {
				t.Fatal("worker still present", err)
			}
			get(volumes, tempName(o))
			pass() // The fake client leaves the Pod behind after Job deletion.
			get(volumes, tempName(o))
			if err := c.api(pods).Delete(ctx, pod.GetName(), meta.DeleteOptions{}); err != nil {
				t.Fatal(err)
			}
			pass()
			if _, err := c.api(volumes).Get(ctx, pvc.GetName(), meta.GetOptions{}); !apierrors.IsNotFound(err) {
				t.Fatal("claim still exists", err)
			}
			pass()
			if field(get(pvs, "photos"), "spec", "claimRef", "uid") != "temporary" {
				t.Fatal("changed PV before release")
			}
			pv.Object["status"] = fields{"phase": "Released"}
			want := ""
			if terminal == "Rebound" {
				want = "other"
				pv.Object["spec"].(fields)["claimRef"].(fields)["uid"] = want
			}
			updatePV()
			pass()
			pass()
			pass()
			if field(get(pvs, "photos"), "spec", "claimRef", "uid") != want {
				t.Fatal("unexpected claimRef")
			}
			done := get(backups, "copy")
			if hasCleanup(done) || field(done, "status", "phase") != s["phase"] || field(done, "status", "cleanup") != "Complete" {
				t.Fatal(done)
			}
		})
	}
}

// One controller in the system namespace serves two identical claim names.
// Both requests use the same cluster repository and keep their own PVCs.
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
	check := probeJob(t, c, repo)
	check.Object["status"] = fields{"conditions": []any{fields{"type": "Complete", "status": "True"}}}
	if _, err := c.api(jobs).UpdateStatus(ctx, check, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass()
	for _, ns := range []string{"photos", "files"} {
		pv := availablePV()
		pv.SetName(ns)
		// Reusing a bound claim is safe even when its reclaim policy is Delete.
		pv.Object["spec"].(fields)["persistentVolumeReclaimPolicy"] = "Delete"
		pv.SetUID(types.UID(ns))
		pv.Object["spec"].(fields)["claimRef"] = fields{"name": "data", "uid": "original", "namespace": ns}
		pv.Object["status"] = fields{"phase": "Bound"}
		if _, err := client.Resource(pvs).Create(ctx, pv, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		pvc := request("PersistentVolumeClaim", "data", fields{"volumeName": ns})
		pvc.SetAPIVersion("v1")
		pvc.SetNamespace(ns)
		pvc.SetUID("original")
		pvc.Object["status"] = fields{"phase": "Bound"}
		if _, err := client.Resource(volumes).Namespace(ns).Create(ctx, pvc, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		o := request("Backup", "copy", fields{"repository": "primary", "source": ns})
		o.SetNamespace(ns)
		o.SetUID(pv.GetUID() + "-" + pvc.GetUID())
		if _, err := client.Resource(backups).Namespace(ns).Create(ctx, o, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		pass()
		deliver(ns)
		pass()
		job, err := client.Resource(jobs).Namespace(ns).Get(ctx, tempName(o), meta.GetOptions{})
		if err != nil || !meta.IsControlledBy(job, o) {
			t.Fatal(ns, err)
		}
		if job.GetNamespace() != ns || job.Object["spec"].(fields)["template"].(fields)["spec"].(fields)["volumes"].([]any)[2].(fields)["persistentVolumeClaim"].(fields)["claimName"] != "data" {
			t.Fatal(job)
		}
	}
	for _, a := range client.Actions() {
		if a.GetVerb() == "delete" || a.GetVerb() == "patch" {
			t.Fatal(a)
		}
	}
}

func TestSourceNeverFallsBackToSameNamedPVC(t *testing.T) {
	ctx := t.Context()
	o := request("Backup", "copy", fields{"source": "photos", "repository": "primary"})
	repo := request("BackupRepository", "primary", fields{"url": "s3:https://example.org/b"})
	repo.SetNamespace("")
	repo.Object["status"] = repositoryStatus(repo, status("Succeeded", "Completed"))
	pvc := request("PersistentVolumeClaim", "photos", fields{"volumeName": "wrong-disk"})
	pvc.SetAPIVersion("v1")
	client := fake.NewSimpleDynamicClient(runtime.NewScheme(), o, pvc)
	c := reconciler{client, "test", "image"}
	if _, err := c.api(repos).Create(ctx, repo, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.sync(ctx, backups, o); err != nil {
		t.Fatal(err)
	}
	live, err := c.api(backups).Get(ctx, "copy", meta.GetOptions{})
	if err != nil || field(live, "status", "phase") != "Failed" || field(live, "status", "reason") != "PVNotFound" {
		t.Fatal(live, err)
	}
}
