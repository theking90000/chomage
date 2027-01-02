package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	quantity "k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
)

const sourceUID = "backup.chomage.dev/source-uid"
const destinationUID = "backup.chomage.dev/destination-uid"
const backupLabel = "backup.chomage.dev/backup-uid"
const restoreLabel = "backup.chomage.dev/restore-uid"
const jobLabel = "backup.chomage.dev/worker"

func backupJobName(o *object) string { return "backup-" + string(o.GetUID()) }

// A backup must never trigger provisioning of an empty volume.
func (c reconciler) checkSource(ctx context.Context, name string) (string, fields, error) {
	claim, err := c.api(volumes).Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "", status("Failed", "ClaimMissing"), nil
	}
	if err != nil {
		return "", nil, err
	}
	if claim.GetUID() == "" || claim.GetDeletionTimestamp() != nil || field(claim, "spec", "volumeMode") == "Block" || field(claim, "status", "phase") == "Lost" {
		return "", status("Failed", "ClaimUnavailable"), nil
	}
	if field(claim, "status", "phase") != "Bound" || field(claim, "spec", "volumeName") == "" {
		return "", status("Failed", "ClaimNotBound"), nil
	}
	return string(claim.GetUID()), nil, nil
}

func (c reconciler) findWorker(ctx context.Context, o *object) (*object, error) {
	name := backupJobName(o)
	if o.GetKind() == "Restore" {
		name = field(o, "status", "jobName")
		if name == "" {
			// Recover a create that succeeded before status was written, even
			// if the claim has since been replaced or the repository is offline.
			list, err := c.api(jobs).List(ctx, meta.ListOptions{LabelSelector: restoreLabel + "=" + string(o.GetUID())})
			if err != nil {
				return nil, err
			}
			for i := range list.Items {
				if meta.IsControlledBy(&list.Items[i], o) {
					return &list.Items[i], nil
				}
			}
			return nil, nil
		}
	}
	job, err := c.api(jobs).Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	return job, err
}

// Jobs and claims share a namespace. Use a bounded DNS label even for
// long PVC names. Recreating the claim must not change its reservation.
func restoreJobName(destination string) string {
	digest := sha256.Sum256([]byte(destination))
	return fmt.Sprintf("restore-%x", digest[:20])
}

func (c reconciler) checkDestination(ctx context.Context, destination string) (string, string, error) {
	pvc, err := c.api(volumes).Get(ctx, destination, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "", "ClaimMissing", nil
	}
	if err != nil {
		return "", "", err
	}
	if pvc.GetDeletionTimestamp() != nil || field(pvc, "spec", "volumeMode") == "Block" {
		return "", "ClaimUnavailable", nil
	}
	name := restoreJobName(destination)
	// During an upgrade a UID-named Job may still be waiting for its Pod.
	workers, err := c.api(jobs).List(ctx, meta.ListOptions{LabelSelector: restoreLabel})
	if err != nil {
		return "", "", err
	}
	for i := range workers.Items {
		var job batch.Job
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(workers.Items[i].Object, &job); err != nil {
			return "", "", err
		}
		if usesClaim(job.Spec.Template.Spec, destination) {
			return "", "DestinationInUse", nil
		}
	}
	list, err := c.api(pods).List(ctx, meta.ListOptions{})
	if err != nil {
		return "", "", err
	}
	for _, p := range list.Items {
		// A background deletion can leave Pods behind after the Job is gone.
		if ref := meta.GetControllerOf(&p); ref != nil && ref.Kind == "Job" && ref.Name == name {
			return "", "DestinationInUse", nil
		}
		var pod core.Pod
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(p.Object, &pod); err != nil {
			return "", "", err
		}
		if pod.Status.Phase == core.PodSucceeded || pod.Status.Phase == core.PodFailed {
			continue
		}
		if usesClaim(pod.Spec, destination) {
			return "", "DestinationInUse", nil
		}
	}
	return string(pvc.GetUID()), "", nil
}

func usesClaim(spec core.PodSpec, name string) bool {
	for _, v := range spec.Volumes {
		if v.PersistentVolumeClaim != nil && v.PersistentVolumeClaim.ClaimName == name {
			return true
		}
	}
	return false
}

func ownsWorker(o, job *object) bool {
	if o.GetKind() == "Backup" && o.GetNamespace() != job.GetNamespace() {
		return o.GetUID() != "" && job.GetLabels()[backupLabel] == string(o.GetUID())
	}
	return meta.IsControlledBy(job, o)
}

// Only remove this request's worker. A later Restore can reuse the Job name.
// Foreground deletion keeps the name reserved while Kubernetes collects Pods.
func (c reconciler) removeWorker(ctx context.Context, o *object, name string) (bool, error) {
	expected := field(o, "status", "jobUID")
	job, err := c.api(jobs).Get(ctx, name, meta.GetOptions{})
	if err == nil {
		uid := job.GetUID()
		if ownsWorker(o, job) && (expected == "" || expected == string(uid)) {
			return false, c.deleteWorker(ctx, job)
		}
	} else if !apierrors.IsNotFound(err) {
		return false, err
	}

	return c.workerPodsGone(ctx, name, expected)
}

// Delete only the observed revision. If the Job completed in the meantime,
// reobserve its result before deciding whether it can be removed.
func (c reconciler) deleteWorker(ctx context.Context, job *object) error {
	if job.GetDeletionTimestamp() != nil {
		return nil
	}
	uid, rv := job.GetUID(), job.GetResourceVersion()
	err := c.api(jobs).Delete(ctx, job.GetName(), meta.DeleteOptions{
		PropagationPolicy: new(meta.DeletePropagationForeground),
		Preconditions:     &meta.Preconditions{UID: &uid, ResourceVersion: &rv},
	})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

func (c reconciler) workerPodsGone(ctx context.Context, name, expected string) (bool, error) {
	// A Job may also have been deleted in the background. Even completed
	// Pods can keep PVC protection active until their objects disappear.
	list, err := c.api(pods).List(ctx, meta.ListOptions{LabelSelector: "batch.kubernetes.io/job-name=" + name})
	if err != nil {
		return false, err
	}
	for i := range list.Items {
		ref := meta.GetControllerOf(&list.Items[i])
		if ref != nil && ref.Kind == "Job" && ref.Name == name && (expected == "" || string(ref.UID) == expected) {
			return false, nil
		}
	}
	return true, nil
}

func (c reconciler) newJob(name string, o, repo *object, secret, claimName string) (*object, error) {
	container := core.Container{
		Name: "restic", Image: c.image, Args: []string{"worker"},
		Resources: core.ResourceRequirements{Requests: core.ResourceList{
			core.ResourceCPU:    quantity.MustParse("50m"),
			core.ResourceMemory: quantity.MustParse("128Mi"),
		}},
		Env: []core.EnvVar{
			{Name: "REPOSITORY", Value: field(repo, "spec", "url")},
			{Name: "OPERATION", Value: o.GetKind()},
			{Name: "REQUEST_UID", Value: string(o.GetUID())},
			{Name: "SNAPSHOT", Value: field(o, "spec", "snapshot")},
		},
		SecurityContext: &core.SecurityContext{AllowPrivilegeEscalation: new(false), ReadOnlyRootFilesystem: new(true),
			Capabilities: &core.Capabilities{Drop: []core.Capability{"ALL"}}},
		VolumeMounts: []core.VolumeMount{{Name: "credentials", MountPath: "/credentials", ReadOnly: true}, {Name: "tmp", MountPath: "/tmp"}},
	}
	mounts := []core.Volume{
		{Name: "credentials", VolumeSource: core.VolumeSource{Secret: &core.SecretVolumeSource{SecretName: secret, Items: []core.KeyToPath{{Key: "repository", Path: "repository"}}}}},
		{Name: "tmp", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}},
	}
	if o.GetKind() != "BackupRepository" {
		ro := o.GetKind() == "Backup"
		container.SecurityContext.Capabilities.Add = []core.Capability{"DAC_OVERRIDE"}
		if ro {
			raw, err := json.Marshal(o.Object["spec"])
			if err != nil {
				return nil, err
			}
			// Escape kubelet variable expansion in user-supplied patterns.
			container.Env = append(container.Env, core.EnvVar{Name: "BACKUP_OPTIONS", Value: strings.ReplaceAll(string(raw), "$", "$$")})
			// Require a controller check after scheduling, when Kubernetes
			// protects the claim from deletion for this Pod.
			container.Env = append(container.Env,
				core.EnvVar{Name: "POD_UID", ValueFrom: &core.EnvVarSource{FieldRef: &core.ObjectFieldSelector{FieldPath: "metadata.uid"}}},
				core.EnvVar{Name: "APPROVED_POD_UID", ValueFrom: &core.EnvVarSource{SecretKeyRef: &core.SecretKeySelector{LocalObjectReference: core.LocalObjectReference{Name: name + "-source"}, Key: "podUID"}}},
			)
			volume := c.namespace + "/" + field(o, "spec", "source")
			container.Env = append(container.Env, core.EnvVar{Name: "BACKUP_VOLUME", Value: volume})
		} else {
			container.SecurityContext.Capabilities.Add = append(container.SecurityContext.Capabilities.Add, "CHOWN", "FOWNER")
		}
		container.VolumeMounts = append(container.VolumeMounts, core.VolumeMount{Name: "data", MountPath: "/data", ReadOnly: ro})
		mounts = append(mounts, core.Volume{Name: "data", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: claimName, ReadOnly: ro}}})
	}
	if expected := expectedID(repo); expected != "" {
		container.Env = append(container.Env, core.EnvVar{Name: "EXPECTED_REPOSITORY_ID", Value: expected})
	}
	if o.GetKind() == "BackupRepository" {
		container.SecurityContext.RunAsUser = new(int64(65532))
		if initialize, _, _ := u.NestedBool(repo.Object, "spec", "initialize"); initialize && expectedID(repo) == "" && readyCondition(repo)["status"] != "True" {
			container.Env = append(container.Env, core.EnvVar{Name: "INITIALIZE", Value: "true"})
		}
	}
	job := batch.Job{
		TypeMeta:   meta.TypeMeta{APIVersion: "batch/v1", Kind: "Job"},
		ObjectMeta: meta.ObjectMeta{Name: name, Namespace: c.namespace, Labels: map[string]string{jobLabel: "true"}, OwnerReferences: []meta.OwnerReference{owner(o)}},
		Spec: batch.JobSpec{BackoffLimit: new(int32(0)), Template: core.PodTemplateSpec{Spec: core.PodSpec{
			RestartPolicy: core.RestartPolicyNever, AutomountServiceAccountToken: new(false), EnableServiceLinks: new(false),
			SecurityContext: &core.PodSecurityContext{SeccompProfile: &core.SeccompProfile{Type: core.SeccompProfileTypeRuntimeDefault}},
			Containers:      []core.Container{container}, Volumes: mounts,
		}}},
	}
	if o.GetKind() == "Restore" {
		job.Labels[restoreLabel] = string(o.GetUID())
	} else if o.GetKind() == "Backup" && c.namespace != o.GetNamespace() {
		job.OwnerReferences = nil
		job.Labels[backupLabel] = string(o.GetUID())
	}
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&job)
	return &object{Object: m}, err
}

func verifiedID(term *core.ContainerStateTerminated) string {
	var result report
	if term.ExitCode != 0 || json.Unmarshal([]byte(term.Message), &result) != nil {
		return ""
	}
	if result.Reason != "Completed" || result.ExitCode != 0 || !resticID.MatchString(result.RepositoryID) {
		return ""
	}
	return result.RepositoryID
}

func (c reconciler) jobStatus(ctx context.Context, o, live *object, old fields) (fields, error) {
	if !ownsWorker(o, live) || (old["jobUID"] != nil && old["jobUID"] != string(live.GetUID())) {
		return status("Failed", "JobConflict"), nil
	}
	var job batch.Job
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(live.Object, &job); err != nil {
		return nil, err
	}
	s := status("Pending", "WaitingForPod")
	s["jobName"] = job.Name
	s["jobUID"] = string(job.UID)
	if o.GetKind() == "Restore" {
		uid := live.GetAnnotations()[destinationUID]
		if uid == "" && live.GetName() != restoreJobName(field(o, "spec", "destination")) {
			// Earlier versions encoded the expected UID in the Job name.
			uid = strings.TrimPrefix(live.GetName(), "restore-")
		}
		pvc, err := c.api(volumes).Get(ctx, field(o, "spec", "destination"), meta.GetOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			return nil, err
		}
		if apierrors.IsNotFound(err) || uid == "" || uid != string(pvc.GetUID()) || pvc.GetDeletionTimestamp() != nil {
			s["phase"], s["reason"] = "Failed", "DestinationChanged"
			return s, nil
		}
	}
	var finished *batch.JobCondition
	for i, cond := range job.Status.Conditions {
		if cond.Status == core.ConditionTrue && (cond.Type == batch.JobComplete || cond.Type == batch.JobFailed) {
			finished = &job.Status.Conditions[i]
		}
	}
	// The Pod may be gone before the Job controller posts Complete. A
	// replacement uses the same name, so only trust this exact Job's report.
	if o.GetKind() == "BackupRepository" && job.UID != "" && string(job.UID) == field(o, "status", "verifiedJobUID") {
		if id := field(o, "status", "repositoryID"); resticID.MatchString(id) {
			s["repositoryID"] = id
			if finished != nil && finished.Type == batch.JobComplete {
				s["phase"], s["reason"] = "Succeeded", "Completed"
				return s, nil
			}
		}
	}
	list, err := c.api(pods).List(ctx, meta.ListOptions{LabelSelector: "batch.kubernetes.io/job-name=" + job.Name})
	if err != nil {
		return nil, err
	}
	// List Pods before checking the PVC so a newly scheduled Pod can
	// never receive approval based on an earlier observation.
	if o.GetKind() == "Backup" {
		uid, invalid, err := c.checkSource(ctx, field(o, "spec", "source"))
		if err != nil {
			return nil, err
		}
		if invalid != nil || uid != live.GetAnnotations()[sourceUID] {
			s["phase"], s["reason"] = "Failed", "SourceChanged"
			return s, nil
		}
	}
	var term *core.ContainerStateTerminated
	for _, p := range list.Items {
		if !meta.IsControlledBy(&p, live) {
			continue
		}
		var pod core.Pod
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(p.Object, &pod); err != nil {
			return nil, err
		}
		s["podName"] = pod.Name
		if o.GetKind() == "Backup" && finished == nil && pod.Spec.NodeName != "" && pod.DeletionTimestamp == nil && pod.Status.Phase == core.PodPending {
			approved, err := c.approveSource(ctx, live, pod)
			if err != nil {
				return nil, err
			}
			if !approved {
				s["phase"], s["reason"] = "Failed", "SourceApprovalConflict"
				return s, nil
			}
		}
		for _, cond := range pod.Status.Conditions {
			if cond.Type == core.PodScheduled && cond.Status == core.ConditionFalse {
				s["reason"] = cond.Reason
			}
		}
		for _, cs := range pod.Status.ContainerStatuses {
			if cs.Name != "restic" {
				continue
			}
			if w := cs.State.Waiting; w != nil {
				s["reason"] = w.Reason
			}
			if cs.State.Running != nil {
				s["phase"] = "Running"
				s["reason"] = "Executing"
			}
			if cs.State.Terminated != nil {
				term = cs.State.Terminated
				// The Pod report can precede the Job controller's terminal
				// condition. Retain the identity without declaring readiness.
				if o.GetKind() == "BackupRepository" {
					if id := verifiedID(term); id != "" {
						s["repositoryID"] = id
					}
				}
			}
		}
	}
	if job.Status.StartTime != nil {
		s["startedAt"] = job.Status.StartTime.UTC().Format(time.RFC3339)
	}
	if finished == nil {
		return s, nil
	}
	s["phase"] = "Failed"
	s["reason"] = finished.Reason
	if finished.Type == batch.JobComplete {
		s["reason"] = "MissingReport"
	}
	end := finished.LastTransitionTime.Time
	if term != nil && !term.FinishedAt.IsZero() {
		end = term.FinishedAt.Time
	}
	s["completedAt"] = end.UTC().Format(time.RFC3339)
	if job.Status.StartTime != nil {
		s["durationSeconds"] = max(int64(0), int64(end.Sub(job.Status.StartTime.Time)/time.Second))
	}
	if term == nil {
		return s, nil
	}
	s["exitCode"] = int64(term.ExitCode)
	var r report
	if json.Unmarshal([]byte(term.Message), &r) != nil || r.Reason == "" {
		if term.ExitCode != 0 && term.Reason != "" {
			s["reason"] = term.Reason
		}
		return s, nil
	}
	if r.Reason == "Completed" {
		if term.ExitCode != 0 || finished.Type != batch.JobComplete {
			return s, nil
		}
		if o.GetKind() == "BackupRepository" {
			if s["repositoryID"] == nil {
				return s, nil
			}
		} else if !resticID.MatchString(r.Snapshot) {
			return s, nil
		}
		s["phase"] = "Succeeded"
	}
	s["reason"] = r.Reason
	if r.ExitCode != 0 || r.Reason == "Completed" {
		s["resticExitCode"] = int64(r.ExitCode)
	}
	if r.Snapshot != "" {
		s["snapshot"] = r.Snapshot
	}
	if o.GetKind() != "BackupRepository" {
		s["bytesProcessed"] = r.BytesProcessed
		s["filesProcessed"] = r.FilesProcessed
		if o.GetKind() == "Backup" {
			s["bytesAdded"] = r.BytesAdded
			if result := r.Retention; result != nil && s["phase"] == "Succeeded" {
				retention := fields{"phase": result.Phase, "reason": result.Reason}
				if result.ExitCode != nil {
					retention["exitCode"] = int64(*result.ExitCode)
				}
				s["retention"] = retention
			}
		}
	}
	if len(r.Warnings) > 0 {
		warnings := []any{}
		for _, w := range r.Warnings {
			warnings = append(warnings, w)
		}
		s["warnings"] = warnings
	}
	return s, nil
}

// A Job-owned Secret gates container startup without granting the worker
// API access. A replacement Pod cannot reuse an earlier Pod's approval.
func (c reconciler) approveSource(ctx context.Context, job *object, pod core.Pod) (bool, error) {
	name := job.GetName() + "-source"
	uid := base64.StdEncoding.EncodeToString([]byte(pod.UID))
	current, err := c.api(secrets).Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		approval := &object{}
		approval.SetAPIVersion("v1")
		approval.SetKind("Secret")
		approval.SetNamespace(c.namespace)
		approval.SetName(name)
		approval.SetOwnerReferences([]meta.OwnerReference{owner(job)})
		approval.Object["immutable"] = true
		approval.Object["data"] = fields{"podUID": uid}
		current, err = c.api(secrets).Create(ctx, approval, meta.CreateOptions{})
	}
	if err != nil {
		return false, err
	}
	return meta.IsControlledBy(current, job) && current.GetDeletionTimestamp() == nil && field(current, "data", "podUID") == uid, nil
}
