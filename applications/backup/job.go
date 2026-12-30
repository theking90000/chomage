package main

import (
	"context"
	"encoding/json"
	"time"

	batch "k8s.io/api/batch/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
)

const jobLabel = "backup.chomage.dev/worker"

func (c reconciler) checkDestination(ctx context.Context, destination string) (string, error) {
	pvc, err := c.api(volumes).Get(ctx, destination, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return "ClaimMissing", nil
	}
	if err != nil {
		return "", err
	}
	if pvc.GetDeletionTimestamp() != nil || field(pvc, "spec", "volumeMode") == "Block" {
		return "ClaimUnavailable", nil
	}
	list, err := c.api(pods).List(ctx, meta.ListOptions{})
	if err != nil {
		return "", err
	}
	for _, p := range list.Items {
		var pod core.Pod
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(p.Object, &pod); err != nil {
			return "", err
		}
		if pod.Status.Phase == core.PodSucceeded || pod.Status.Phase == core.PodFailed {
			continue
		}
		for _, v := range pod.Spec.Volumes {
			if v.PersistentVolumeClaim != nil && v.PersistentVolumeClaim.ClaimName == destination {
				return "DestinationInUse", nil
			}
		}
	}
	return "", nil
}

func (c reconciler) newJob(name string, o, repo *object, secret, claimName string) (*object, error) {
	container := core.Container{
		Name: "restic", Image: c.image, Args: []string{"worker"},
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
		if !ro {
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
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&job)
	return &object{Object: m}, err
}

func (c reconciler) jobStatus(ctx context.Context, o, live *object, old fields) (fields, error) {
	if !meta.IsControlledBy(live, o) || (old["jobUID"] != nil && old["jobUID"] != string(live.GetUID())) {
		return status("Failed", "JobConflict"), nil
	}
	var job batch.Job
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(live.Object, &job); err != nil {
		return nil, err
	}
	s := status("Pending", "WaitingForPod")
	s["jobName"] = job.Name
	s["jobUID"] = string(job.UID)
	var finished *batch.JobCondition
	for i, cond := range job.Status.Conditions {
		if cond.Status == core.ConditionTrue && (cond.Type == batch.JobComplete || cond.Type == batch.JobFailed) {
			finished = &job.Status.Conditions[i]
		}
	}
	// Once the ID is recorded, a completed check stays valid even after
	// Kubernetes garbage-collects its Pod and termination message.
	if o.GetKind() == "BackupRepository" && finished != nil && finished.Type == batch.JobComplete && repositoryReady(o) {
		return fields{"phase": "Succeeded", "reason": "Completed", "repositoryID": expectedID(o)}, nil
	}
	list, err := c.api(pods).List(ctx, meta.ListOptions{LabelSelector: "batch.kubernetes.io/job-name=" + job.Name})
	if err != nil {
		return nil, err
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
			s["repositoryID"] = r.RepositoryID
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
