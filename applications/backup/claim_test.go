package main

import (
	"testing"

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
