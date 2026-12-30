package main

import (
	"testing"
	"time"

	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
)

func probeJob(t *testing.T, c reconciler, repo *object) *object {
	t.Helper()
	list, err := c.api(jobs).List(t.Context(), meta.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range list.Items {
		if meta.IsControlledBy(&list.Items[i], repo) {
			return &list.Items[i]
		}
	}
	t.Fatal("missing repository check")
	return nil
}

func TestRepositoryCondition(t *testing.T) {
	repo := request("BackupRepository", "primary", fields{})
	repo.SetGeneration(2)
	for _, tc := range []struct{ phase, detail, state, reason string }{
		{"Pending", "WaitingForCredential", "Unknown", "WaitingForCredential"},
		{"Running", "Executing", "Unknown", "VerifyingAccess"},
		{"Failed", "InvalidPassword", "False", "InvalidPassword"},
		{"Failed", "sensitive diagnostic", "False", "VerificationFailed"},
		{"Succeeded", "Completed", "True", "RepositoryAccessible"},
	} {
		prev := readyCondition(repo)
		const past = "2020-01-01T00:00:00Z"
		if prev != nil {
			repo.Object["status"].(fields)["conditions"].([]any)[0].(fields)["lastTransitionTime"] = past
		}
		observed := status(tc.phase, tc.detail)
		observed["jobName"] = "internal"
		s := repositoryStatus(repo, observed)
		repo.Object["status"] = s
		condition := readyCondition(repo)
		if len(s) != 1 || len(s["conditions"].([]any)) != 1 || len(condition) != 6 || condition["status"] != tc.state || condition["reason"] != tc.reason || condition["message"] == "" || condition["observedGeneration"] != int64(2) {
			t.Fatal(s)
		}
		stamp := condition["lastTransitionTime"].(string)
		if _, err := time.Parse(time.RFC3339, stamp); err != nil || (stamp == past) != (prev["status"] == tc.state) {
			t.Fatal(s, err)
		}
		if repositoryReady(repo) != (tc.state == "True") {
			t.Fatal(s)
		}
	}
	repo.SetGeneration(3)
	if repositoryReady(repo) {
		t.Fatal("stale condition authorized work")
	}
}

func TestCredentialRotationRechecksRepository(t *testing.T) {
	ctx := t.Context()
	repo := request("BackupRepository", "primary", fields{"url": "s3:https://example.org/b", "credentialRef": fields{"name": "cred"}})
	repo.SetNamespace("")
	repo.SetGeneration(1)
	client := fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[resource]string{jobs: "JobList", pods: "PodList"})
	c := reconciler{client, "system", "image"}
	if _, err := c.api(repos).Create(ctx, repo, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass := func(want string) {
		t.Helper()
		if _, err := c.sync(ctx, repos, repo); err != nil {
			t.Fatal(err)
		}
		var err error
		repo, err = c.api(repos).Get(ctx, "primary", meta.GetOptions{})
		if err != nil || readyCondition(repo)["status"] != want || len(repo.Object["status"].(fields)) != 1 {
			t.Fatal(repo, err)
		}
	}
	rotate := func(version string) {
		s, err := c.api(secrets).Get(ctx, "repository-primary", meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		s.Object["data"] = fields{"repository": "e30="}
		s.SetResourceVersion(version)
		if _, err = c.api(secrets).Update(ctx, s, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	pass("Unknown")
	rotate("1")
	pass("Unknown")
	job := probeJob(t, c, repo)
	job.Object["status"] = fields{"conditions": []any{fields{"type": "Complete", "status": "True"}}}
	if _, err := c.api(jobs).UpdateStatus(ctx, job, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pass("True")
	client.ClearActions()
	pass("True")
	for _, action := range client.Actions() {
		if action.GetVerb() != "get" {
			t.Fatal(action)
		}
	}
	rotate("2")
	pass("Unknown")
	list, err := c.api(jobs).List(ctx, meta.ListOptions{})
	if err != nil || len(list.Items) != 2 {
		t.Fatal(list, err)
	}
	for _, r := range []resource{backups, restores} {
		o := request("Backup", "copy", fields{"repository": "primary"})
		if r == restores {
			o.SetKind("Restore")
		}
		s, err := c.observe(ctx, r, o, nil)
		if err != nil || s["reason"] != "RepositoryUnavailable" {
			t.Fatal(s, err)
		}
	}
}

func TestInitializationOnlyOnOptedInProbe(t *testing.T) {
	c := reconciler{namespace: "test", image: "test"}
	for _, kind := range []string{"BackupRepository", "Backup", "Restore"} {
		for _, setting := range []any{nil, false, true} {
			repo := request("BackupRepository", "primary", fields{})
			if setting != nil {
				repo.Object["spec"].(fields)["initialize"] = setting
			}
			job, err := c.newJob("check", request(kind, "test", fields{}), repo, "credential", "claim")
			if err != nil {
				t.Fatal(err)
			}
			env := job.Object["spec"].(fields)["template"].(fields)["spec"].(fields)["containers"].([]any)[0].(fields)["env"].([]any)
			enabled := false
			for _, item := range env {
				v := item.(fields)
				if v["name"] == "INITIALIZE" {
					enabled = v["value"] == "true"
				}
			}
			if enabled != (kind == "BackupRepository" && setting == true) {
				t.Fatal(kind, setting, env)
			}
		}
	}
}
