package main

import (
	"context"
	"reflect"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const (
	credentialVersion = "backup.chomage.dev/credential-version"
	requestedID       = "backup.chomage.dev/requested-id"
)

// A nil result permits creation. Keep one name across rotations so even a
// delayed initialization Pod must disappear before another check starts.
func (c reconciler) observeProbe(ctx context.Context, repo *object, name string, inputs map[string]string) (fields, error) {
	pin := field(repo, "spec", "repositoryID")
	mismatch := pin != "" && pin != expectedID(repo)
	job, err := c.api(jobs).Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		if mismatch {
			return status("Failed", "RepositoryMismatch"), nil
		}
		gone, err := c.workerPodsGone(ctx, name, "")
		if err != nil || !gone {
			return status("Pending", "WaitingForWorkerDeletion"), err
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !meta.IsControlledBy(job, repo) {
		return status("Failed", "JobConflict"), nil
	}
	annotations := job.GetAnnotations()
	current := inputs != nil && annotations[credentialVersion] == inputs[credentialVersion] && annotations[requestedID] == pin
	if current && !mismatch && job.GetDeletionTimestamp() == nil {
		return c.jobStatus(ctx, repo, job, nil)
	}

	// A restart or rotation can race the first successful status write.
	// Save that identity before deletion, without approving the new inputs.
	if field(repo, "status", "repositoryID") == "" {
		result, err := c.jobStatus(ctx, repo, job, nil)
		if err != nil {
			return nil, err
		}
		id, _ := result["repositoryID"].(string)
		if resticID.MatchString(id) {
			return fields{"phase": "Pending", "reason": "ReplacingProbe", "repositoryID": id}, nil
		}
		// Only a running Restic worker needs time to finish. Retire stale
		// waiting Pods before they can start with obsolete initialization inputs.
		if result["phase"] == "Running" {
			return result, nil
		}
	}
	return status("Pending", "WaitingForWorkerDeletion"), c.deleteWorker(ctx, job)
}

func readyCondition(repo *object) fields {
	conditions, _, _ := u.NestedSlice(repo.Object, "status", "conditions")
	for _, entry := range conditions {
		if condition, ok := entry.(fields); ok && condition["type"] == "Ready" {
			return condition
		}
	}
	return nil
}

func expectedID(repo *object) string {
	if known := field(repo, "status", "repositoryID"); known != "" {
		return known
	}
	return field(repo, "spec", "repositoryID")
}

func repositoryReady(repo *object) bool {
	condition := readyCondition(repo)
	return field(repo, "status", "repositoryID") != "" && condition["status"] == "True" && condition["observedGeneration"] == repo.GetGeneration()
}

// Publish only repository access information. Keep Pod diagnostics and
// potentially sensitive provider output out of the cluster-wide resource.
func repositoryStatus(repo *object, check fields) fields {
	known := field(repo, "status", "repositoryID")
	state, reason, message := "Unknown", "VerifyingAccess", "Checking access to the Restic repository."
	switch check["phase"] {
	case "Succeeded":
		id, _ := check["repositoryID"].(string)
		switch {
		case !resticID.MatchString(id):
			state, reason, message = "False", "VerificationFailed", "Restic did not return a valid repository ID."
		case expectedID(repo) != "" && expectedID(repo) != id:
			state, reason, message = "False", "RepositoryMismatch", "The repository ID differs from the expected ID."
		default:
			known = id
			state, reason, message = "True", "RepositoryAccessible", "Restic opened the repository successfully."
		}
	case "Pending", "Running":
		if id, ok := check["repositoryID"].(string); ok && resticID.MatchString(id) {
			if known == "" {
				known = id
			}
			if check["jobUID"] != nil {
				reason, message = "AwaitingJobCompletion", "Restic verified the repository. Waiting for the Job to complete."
			}
		}
	case "Failed":
		state, reason, message = "False", "VerificationFailed", "Could not verify access to the Restic repository."
	}
	switch check["reason"] {
	case "MissingReport":
		state, reason, message = "False", "MissingReport", "No verified report for this Job. Check the BackupRepository CRD and rotate the credential to retry."
	case "WaitingForCredential":
		reason, message = "WaitingForCredential", "Waiting for Chomage to deliver the repository credential."
	case "CredentialConflict":
		state, reason, message = "False", "CredentialConflict", "Check the requested Secret's owner and credential annotation."
	case "InvalidCredential":
		state, reason, message = "False", "InvalidCredential", "Check the repository credential format and required fields."
	case "InvalidRepository":
		state, reason, message = "False", "InvalidRepository", "Check the repository URL."
	case "InvalidPassword":
		state, reason, message = "False", "InvalidPassword", "Restic could not unlock the repository."
	case "RepositoryLost":
		state, reason, message = "False", "RepositoryLost", "The expected repository is missing. Check the storage location and recover the original repository."
	case "RepositoryMismatch":
		state, reason, message = "False", "RepositoryMismatch", "The repository ID differs from the expected ID."
	case "RepositoryNotFound":
		state, reason, message = "False", "RepositoryNotFound", "Check the URL and confirm that the repository is initialized."
	case "InitializationFailed":
		state, reason, message = "False", "InitializationFailed", "Restic could not initialize the repository. Check the URL, existing data and write permissions."
	case "RepositoryLocked":
		state, reason, message = "False", "RepositoryLocked", "Restic could not acquire the repository lock."
	}
	previous := readyCondition(repo)
	transition, _ := previous["lastTransitionTime"].(string)
	if previous["status"] != state || transition == "" {
		transition = time.Now().UTC().Format(time.RFC3339)
	}
	result := fields{"conditions": []any{fields{
		"type": "Ready", "status": state, "reason": reason, "message": message,
		"observedGeneration": repo.GetGeneration(), "lastTransitionTime": transition,
	}}}
	if known != "" {
		result["repositoryID"] = known
		// Older CRDs prune the optional UID. Include it with a real status
		// change or retain it, but never issue a write just to add it back.
		uid, _ := check["jobUID"].(string)
		if uid != "" && check["repositoryID"] == known && !reflect.DeepEqual(repo.Object["status"], result) {
			result["verifiedJobUID"] = uid
		}
	}
	return result
}
