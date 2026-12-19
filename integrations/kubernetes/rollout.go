package kubernetes

import appsv1 "k8s.io/api/apps/v1"

// DeploymentRollout evaluates only the current generation. During a rolling
// update an old replica can still serve while its replacement is unavailable.
func DeploymentRollout(d *appsv1.Deployment) (ready, failed bool) {
	s := &d.Status
	if d.DeletionTimestamp != nil || d.Generation < 1 || s.ObservedGeneration != d.Generation {
		return false, false
	}
	for _, c := range s.Conditions {
		if c.Type == appsv1.DeploymentProgressing && c.Status == "False" && c.Reason == "ProgressDeadlineExceeded" {
			return false, true
		}
	}
	if d.Spec.Replicas == nil || *d.Spec.Replicas < 1 {
		return false, false
	}
	want := *d.Spec.Replicas
	return s.Replicas == want && s.UpdatedReplicas == want && s.ReadyReplicas == want &&
		s.AvailableReplicas == want && s.UnavailableReplicas == 0, false
}
