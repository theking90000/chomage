package main

import (
	"reflect"
	"strings"
	"testing"
	"time"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
)

const testID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func completeProbe(t *testing.T, c reconciler, job *object) {
	t.Helper()
	ctx := t.Context()
	job.SetUID("probe")
	job.Object["status"] = fields{"conditions": []any{fields{"type": "Complete", "status": "True"}}}
	if _, err := c.api(jobs).UpdateStatus(ctx, job, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	createProbePod(t, c, job, fields{"terminated": fields{"message": `{"reason":"Completed","repositoryID":"` + testID + `"}`}})
}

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
		if tc.state == "True" {
			observed["repositoryID"] = testID
		}
		s := repositoryStatus(repo, observed)
		repo.Object["status"] = s
		condition := readyCondition(repo)
		if s["jobName"] != nil || len(s["conditions"].([]any)) != 1 || len(condition) != 6 || condition["status"] != tc.state || condition["reason"] != tc.reason || condition["message"] == "" || condition["observedGeneration"] != int64(2) {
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

func TestRepositoryProbeReplacement(t *testing.T) {
	for _, scenario := range []string{"verified", "pending", "restart", "pod finished", "pin", "conflicting pin"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			repo := request("BackupRepository", "primary", fields{"initialize": true, "url": "s3:https://example.org/b", "credentialRef": fields{"name": "cred"}})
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
				if err != nil || readyCondition(repo)["status"] != want {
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
			if job.GetName() != "check-primary" || job.GetAnnotations()[credentialVersion] != "1" {
				t.Fatal(job)
			}
			switch scenario {
			case "verified":
				completeProbe(t, c, job)
				pass("True")
				client.ClearActions()
				pass("True")
				for _, action := range client.Actions() {
					if action.GetVerb() != "get" {
						t.Fatal(action)
					}
				}
				rotate("2")
			case "restart", "conflicting pin":
				completeProbe(t, c, job)
				// The controller never observed the successful Job before the input changed.
				c = reconciler{client, "system", "image"}
				if scenario == "restart" {
					rotate("2")
				}
			case "pod finished":
				completeProbe(t, c, job)
				// The Pod has a successful report but the Job controller hasn't caught up.
				job.Object["status"] = fields{"active": int64(1)}
				if _, err := c.api(jobs).UpdateStatus(ctx, job, meta.UpdateOptions{}); err != nil {
					t.Fatal(err)
				}
				rotate("2")
			case "pending":
				rotate("2")
			}
			if scenario == "pin" || scenario == "conflicting pin" {
				spec := repo.Object["spec"].(fields)
				spec["initialize"] = false
				spec["repositoryID"] = testID
				if scenario == "conflicting pin" {
					spec["repositoryID"] = strings.Repeat("a", 64)
				}
				repo.SetGeneration(2)
				if _, err := c.api(repos).Update(ctx, repo, meta.UpdateOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "restart" || scenario == "pod finished" || scenario == "conflicting pin" {
				pass("Unknown")
				if field(repo, "status", "repositoryID") != testID || probeJob(t, c, repo).GetName() != job.GetName() {
					t.Fatal("completed check deleted before identity was persisted")
				}
			}
			noJobs := func() {
				t.Helper()
				list, err := c.api(jobs).List(ctx, meta.ListOptions{})
				if err != nil || len(list.Items) != 0 {
					t.Fatal(list, err)
				}
			}
			pass("Unknown")
			noJobs()
			switch scenario {
			case "conflicting pin":
				pass("False")
				if readyCondition(repo)["reason"] != "RepositoryMismatch" {
					t.Fatal(repo)
				}
				noJobs()
				return
			case "restart", "verified", "pod finished":
				pass("Unknown") // The fake client leaves the old Pod behind.
				noJobs()
				if err := c.api(pods).Delete(ctx, "verification", meta.DeleteOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			pass("Unknown")
			next := probeJob(t, c, repo)
			if next.GetName() != job.GetName() || next.GetAnnotations()[requestedID] != field(repo, "spec", "repositoryID") {
				t.Fatal(next)
			}
			if scenario != "pin" && next.GetAnnotations()[credentialVersion] != "2" {
				t.Fatal(next)
			}
			env := map[string]any{}
			for _, item := range next.Object["spec"].(fields)["template"].(fields)["spec"].(fields)["containers"].([]any)[0].(fields)["env"].([]any) {
				v := item.(fields)
				env[v["name"].(string)] = v["value"]
			}
			if scenario == "pending" {
				if env["INITIALIZE"] != "true" {
					t.Fatal(env)
				}
			} else if env["INITIALIZE"] != nil || env["EXPECTED_REPOSITORY_ID"] != testID {
				t.Fatal(env)
			}
			claim := request("PersistentVolumeClaim", "data", fields{"volumeName": "disk"})
			claim.SetAPIVersion("v1")
			claim.SetNamespace(c.namespace)
			claim.Object["status"] = fields{"phase": "Bound"}
			if _, err := c.api(volumes).Create(ctx, claim, meta.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			for _, r := range []resource{backups, restores} {
				o := request("Backup", "copy", fields{"repository": "primary", "source": "data"})
				if r == restores {
					o.SetKind("Restore")
				}
				s, err := c.observe(ctx, r, o, nil)
				if err != nil || s["reason"] != "RepositoryUnavailable" {
					t.Fatal(s, err)
				}
			}

			completeProbe(t, c, next)
			pass("True")
			if field(repo, "status", "repositoryID") != testID {
				t.Fatal(repo)
			}
		})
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

func TestPreserveRepositoryIdentity(t *testing.T) {
	repo := request("BackupRepository", "primary", fields{"initialize": true})
	repo.Object["status"] = repositoryStatus(repo, fields{"phase": "Succeeded", "repositoryID": testID})
	for _, reason := range []string{"WaitingForCredential", "RepositoryLost", "RepositoryMismatch", "InvalidPassword"} {
		repo.Object["status"] = repositoryStatus(repo, status("Failed", reason))
		if expectedID(repo) != testID || repositoryReady(repo) || readyCondition(repo)["reason"] != reason {
			t.Fatal(repo)
		}
	}
	pinned := request("BackupRepository", "primary", fields{"repositoryID": testID})
	pinned.Object["status"] = repositoryStatus(pinned, fields{"phase": "Succeeded", "repositoryID": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"})
	if readyCondition(pinned)["reason"] != "RepositoryMismatch" || field(pinned, "status", "repositoryID") != "" {
		t.Fatal(pinned)
	}
}

func TestUnverifiedReportCannotSetIdentity(t *testing.T) {
	for _, term := range []core.ContainerStateTerminated{
		{ExitCode: 1, Message: `{"reason":"Completed","repositoryID":"` + testID + `"}`},
		{Message: `{"reason":"RepositoryMismatch","repositoryID":"` + testID + `"}`},
		{Message: `{"reason":"Completed","exitCode":1,"repositoryID":"` + testID + `"}`},
		{Message: `{"reason":"Completed","repositoryID":"invalid"}`},
		{Message: `{"reason":"Completed"`},
	} {
		if id := verifiedID(&term); id != "" {
			t.Fatal("unexpected identity", id)
		}
	}
}

func newProbeFixture(t *testing.T) (reconciler, *object, *object) {
	t.Helper()
	ctx := t.Context()
	repo := request("BackupRepository", "primary", fields{"initialize": true})
	repo.SetNamespace("")
	c := reconciler{fake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[resource]string{pods: "PodList"}), "system", "image"}
	job, err := c.newJob("check-primary", repo, repo, "secret", "")
	if err != nil {
		t.Fatal(err)
	}
	job.SetUID("initial")
	job.SetAnnotations(map[string]string{credentialVersion: "1"})
	if _, err := c.api(jobs).Create(ctx, job, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	return c, repo, job
}

func createProbePod(t *testing.T, c reconciler, job *object, state fields) *object {
	t.Helper()
	pod := request("Pod", "verification", fields{})
	pod.SetAPIVersion("v1")
	pod.SetNamespace(c.namespace)
	pod.SetOwnerReferences([]meta.OwnerReference{owner(job)})
	pod.SetLabels(map[string]string{"batch.kubernetes.io/job-name": job.GetName()})
	if state == nil {
		pod.Object["status"] = fields{"phase": "Pending", "conditions": []any{fields{"type": "PodScheduled", "status": "False", "reason": "Unschedulable"}}}
	} else {
		pod.Object["status"] = fields{"containerStatuses": []any{fields{"name": "restic", "state": state}}}
	}
	if _, err := c.api(pods).Create(t.Context(), pod, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	return pod
}

func TestPinRetiresUnstartedProbe(t *testing.T) {
	for _, state := range []fields{nil, {"waiting": fields{"reason": "ImagePullBackOff"}}} {
		c, repo, job := newProbeFixture(t)
		createProbePod(t, c, job, state)
		repo.Object["spec"] = fields{"initialize": false, "repositoryID": testID}
		changed := map[string]string{credentialVersion: "1", requestedID: testID}
		for i := 0; i < 2; i++ {
			result, err := c.observeProbe(t.Context(), repo, job.GetName(), changed)
			if err != nil || result["reason"] != "WaitingForWorkerDeletion" {
				t.Fatal("expected retirement followed by waiting for the old Pod", result, err)
			}
		}
		if _, err := c.api(jobs).Get(t.Context(), job.GetName(), meta.GetOptions{}); !apierrors.IsNotFound(err) {
			t.Fatal("obsolete initialization Job remains", err)
		}
	}
}

func TestPrunedJobUIDDoesNotTriggerStatusWrites(t *testing.T) {
	repo := request("BackupRepository", "primary", fields{})
	check := fields{"repositoryID": testID, "jobUID": "worker"}
	for _, phase := range []string{"Pending", "Succeeded"} {
		check["phase"] = phase
		saved := repositoryStatus(repo, check)
		if saved["verifiedJobUID"] != "worker" {
			t.Fatal(saved)
		}
		delete(saved, "verifiedJobUID") // API server with the previous CRD
		repo.Object["status"] = saved
		if next := repositoryStatus(repo, check); !reflect.DeepEqual(next, saved) {
			t.Fatal("unnecessary status update", next)
		}
	}
	if !repositoryReady(repo) {
		t.Fatal(repo)
	}
}

func TestRotationWaitsForFirstWorkerReport(t *testing.T) {
	ctx := t.Context()
	c, repo, job := newProbeFixture(t)
	state := fields{"running": fields{}}
	pod := createProbePod(t, c, job, state)
	observe := func() {
		t.Helper()
		result, err := c.observeProbe(ctx, repo, job.GetName(), map[string]string{credentialVersion: "2"})
		if err != nil || result == nil {
			t.Fatal(result, err)
		}
		repo.Object["status"] = repositoryStatus(repo, result)
		if repositoryReady(repo) {
			t.Fatal("obsolete worker authorized the new credential")
		}
	}
	observe()
	if _, err := c.api(jobs).Get(ctx, job.GetName(), meta.GetOptions{}); err != nil {
		t.Fatal("deleted running worker", err)
	}
	delete(state, "running")
	state["terminated"] = fields{"message": `{"reason":"Completed","repositoryID":"` + testID + `"}`}
	if _, err := c.api(pods).UpdateStatus(ctx, pod, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	observe()
	if expectedID(repo) != testID {
		t.Fatal("lost worker report")
	}
	if _, err := c.api(jobs).Get(ctx, job.GetName(), meta.GetOptions{}); err != nil {
		t.Fatal("deleted Job before saving report", err)
	}
	observe()
	if _, err := c.api(jobs).Get(ctx, job.GetName(), meta.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("obsolete Job was not retired", err)
	}
}

func TestEarlyReportBelongsToOneJob(t *testing.T) {
	ctx := t.Context()
	c, repo, job := newProbeFixture(t)
	completeProbe(t, c, job)
	complete := job.Object["status"]
	delete(job.Object, "status")
	observe := func(want string) {
		t.Helper()
		result, err := c.jobStatus(ctx, repo, job, nil)
		if err != nil {
			t.Fatal(err)
		}
		repo.Object["status"] = repositoryStatus(repo, result)
		if readyCondition(repo)["status"] != want {
			t.Fatal(repo)
		}
	}
	observe("Unknown")
	if field(repo, "status", "verifiedJobUID") != string(job.GetUID()) {
		t.Fatal(repo)
	}
	if err := c.api(pods).Delete(ctx, "verification", meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	observe("Unknown")
	job.Object["status"] = complete
	observe("True")
	job.SetUID("replacement")
	observe("False")
}
