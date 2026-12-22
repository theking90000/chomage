package delivery

import (
	"context"
	"fmt"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const recovery = ". To recover, commit selfUpdate: false and a known-good platform pin, then run chomage"
const platformSync = "platform Kustomization at the selected bundle revision"

// Require the same unique Cluster and platform Application as the checkout.
// The instance Kustomization's status alone cannot prove these still exist.
func (k client) liveDeclarations(ctx context.Context) (kubernetes.Fields, deliveryState, error) {
	cluster := kubernetes.Resource(distribution.APIVersion("Cluster"), "Cluster", coreapi.DefaultWorkloads, k.config.Cluster.Name, nil)
	clusters, err := k.list(ctx, cluster.APIVersion, cluster.Kind, collection(cluster))
	if err != nil {
		return nil, deliveryState{}, fmt.Errorf("cannot observe the live Cluster for platform delegation, %w", observe.ErrRead)
	}
	if len(clusters) != 1 || !sameObject(cluster, clusters[0]) || !fluxsource.SyncedBy(clusters[0], flux.Binding, coreapi.DefaultSync) {
		return nil, deliveryState{"expected one active Git-managed Cluster, check the instance Kustomization", blocked}, nil
	}
	enabled, valid := fluxsource.Delegation(clusters[0])
	if !valid || enabled != k.config.Cluster.Operator.SelfUpdate {
		return nil, deliveryState{"stale Cluster self-update delegation, check the applied Git revision", blocked}, nil
	}
	app, err := k.get(ctx, kubernetes.Resource(distribution.APIVersion("Application"), "Application", coreapi.DefaultWorkloads, coreapi.PlatformName, nil))
	if err != nil {
		return nil, deliveryState{}, fmt.Errorf("cannot observe the live platform Application, %w", observe.ErrRead)
	}
	want := k.config.Applications[coreapi.PlatformName]
	got := fluxsource.Application(app)
	if !fluxsource.SyncedBy(app, flux.Binding, coreapi.DefaultSync) || !got.ValidPlatform() || got.Package != want.Package || got.Digest != want.Digest || got.Version != want.Version {
		return nil, deliveryState{message: "waiting for Git to publish the declared Application/chomage in Kubernetes"}, nil
	}
	return app, deliveryState{}, nil
}

func (k client) delegatedStatus(ctx context.Context, app kubernetes.Fields, selected bool) (deliveryState, error) {
	if !selected {
		deployment, err := k.get(ctx, kubernetes.Resource("apps/v1", "Deployment", coreapi.OperatorNamespace, flux.Operator, nil))
		if err != nil {
			return deliveryState{}, err
		}
		available, _ := child(deployment, "status")["availableReplicas"].(float64)
		if available < 1 || child(deployment, "metadata")["generation"] != child(deployment, "status")["observedGeneration"] || field(deployment, "spec", "template", "spec", "serviceAccountName") != flux.Operator {
			return deliveryState{"operator unavailable to select the Git bundle digest" + recovery, blocked}, nil
		}
	}
	ready := condition(app, "Ready")
	if gen := child(app, "metadata")["generation"]; gen == nil || ready["observedGeneration"] != gen || child(app, "status")["observedGeneration"] != gen {
		return deliveryState{message: "waiting for the operator to observe Application/chomage at the applied Git revision" + recovery}, nil
	}
	health := fluxsource.Health(app)
	// The CLI checks Flux directly before reading Application status. Wait
	// for the operator to catch up after a recovery or a new bootstrap grant.
	switch field(ready, "reason") {
	case "ReconciliationFailed", "ReconciliationStalled", "ReconciliationSuspended", "Progressing":
		return deliveryState{message: "waiting for the operator to observe the platform rollout"}, nil
	case "SourcePatchRejected":
		return deliveryState{message: "platform digest patch rejected, check for concurrent source changes and the admission policy" + recovery}, nil
	case "BootstrapRequired", "BootstrapManaged", "AwaitingDelegation":
		return deliveryState{message: "self-update delegation unavailable, check the bootstrap resources and operator grants" + recovery}, nil
	case "Reconciled", "SourceReconciled":
		if selected && health == fluxsource.Ready {
			return deliveryState{}, nil
		}
	case "WaitingForGit", "GitSyncFailed", "GitSyncStalled", "GitSyncSuspended", "ClusterNotReady":
		return deliveryState{message: "waiting for the operator to observe the applied Git revision and Cluster"}, nil
	case "Terminating", "SourceMissing", "SourcePathChanged":
		return deliveryState{message: "waiting for the operator to observe the platform source"}, nil
	default:
		if health == fluxsource.Failed || health == fluxsource.Stalled {
			return deliveryState{"operator refused the platform declaration or source ownership, inspect Application/chomage" + recovery, blocked}, nil
		}
		return deliveryState{"operator could not confirm the platform source, inspect Application/chomage", unknown}, nil
	}
	if !selected {
		return deliveryState{message: "waiting for the operator to select the Git bundle digest" + recovery}, nil
	}
	return deliveryState{message: "waiting for the operator to verify the selected digest" + recovery}, nil
}

// The platform Kustomization waits for all platform releases. During a health wait
// the attempted revision advances before the applied revision. Inspect the
// children in that window to expose the cause of the wait.
func (k client) bundleStatus(ctx context.Context, source, schemas, sync kubernetes.Fields) (deliveryState, error) {
	if !current(source, "OCIRepository", "") {
		return fluxWait(source, "", "the pinned Chomage OCI artifact"), nil
	}
	revision := field(source, "status", "artifact", "revision")
	if state := platformInventory(sync, revision); state.stop != "" {
		return state, nil
	}
	if !current(schemas, "Kustomization", revision) {
		return fluxWait(schemas, revision, "CRD Kustomization at the selected bundle revision"), nil
	}
	applied := current(sync, "Kustomization", revision)
	if !applied {
		ready := condition(sync, "Ready")
		if !fluxsource.ReconciliationEnabled(child(sync, "spec")) || fluxsource.Health(sync) == fluxsource.Stalled || field(sync, "status", "lastAttemptedRevision") != revision ||
			ready["status"] == "False" && ready["reason"] != "HealthCheckFailed" {
			return fluxWait(sync, revision, platformSync), nil
		}
	}
	const ns = coreapi.PlatformNamespace
	components := flux.PlatformComponents()
	var objects []kubernetes.Object
	for _, component := range components {
		objects = append(objects,
			kubernetes.Resource("helm.toolkit.fluxcd.io/v2", "HelmRelease", component.Namespace, component.Name, nil))
	}
	live, err := k.readAll(ctx, objects)
	if err != nil {
		return deliveryState{}, err
	}
	// Observe every release before choosing what to wait for. A pending
	// component must not hide a later suspended or stalled one.
	checks := make([]componentCheck, len(components))
	for i, component := range components {
		release := live[i]
		spec := child(release, "spec")
		if release != nil && (!fluxsource.SyncedBy(release, coreapi.PlatformSource, ns) || !component.ValidRelease(spec, k.config.PullRegistry())) {
			checks[i] = componentCheck{
				ComponentStatus{component.Name, "Blocked", "unverified ownership, installer or chart"},
				deliveryState{"unverified Flux ownership, installer or chart for HelmRelease/" + component.Name, blocked},
			}
			continue
		}
		checks[i].status = componentStatus(component, release)
		switch checks[i].status.State {
		case "Ready":
			values := child(spec, "values")
			if component.Name == flux.Editor && field(values, "binding") != coreapi.DefaultSync+"/"+flux.Binding {
				checks[i].block("editor HelmRelease targets an unexpected Git binding")
			} else if component.Chart == coreapi.OperatorPackage && field(values, "workloadNamespace") != coreapi.DefaultWorkloads {
				checks[i].block(component.Name + " HelmRelease targets an unexpected workload namespace")
			}
		case "Missing":
			checks[i].wait.message = "waiting for Flux to restore HelmRelease/" + component.Name
			if !applied {
				checks[i].wait.message = "waiting for " + platformSync
			}
		default:
			pin := field(spec, "chart", "spec", "ref", "digest")
			checks[i].wait = fluxWait(release, pin, "HelmRelease/"+component.Name+" at the selected chart digest")
		}
	}
	if applied && componentWait(checks).message == "" {
		for i, c := range components {
			objects[i] = kubernetes.Resource("apps/v1", "Deployment", c.Namespace, c.Name, nil)
		}
		deployments, err := k.readAll(ctx, objects)
		if err != nil {
			return deliveryState{}, err
		}
		for i, c := range components {
			if err := checks[i].deployment(c, child(child(live[i], "spec"), "values"), deployments[i]); err != nil {
				return deliveryState{}, err
			}
		}
	}
	k.podDiagnostics(ctx, components, checks)
	if k.reportComponents != nil {
		snapshot := make([]ComponentStatus, len(checks))
		for i, check := range checks {
			snapshot[i] = check.status
		}
		k.reportComponents(snapshot)
	}
	if state := componentWait(checks); state.message != "" {
		return state, nil
	}
	if !applied {
		return fluxWait(sync, revision, platformSync), nil
	}
	return deliveryState{}, nil
}

type componentCheck struct {
	status ComponentStatus
	wait   deliveryState
}

func (c *componentCheck) block(message string) {
	c.status.State, c.status.Reason = "Blocked", message
	c.wait = deliveryState{message, blocked}
}

func componentWait(checks []componentCheck) deliveryState {
	var waiting deliveryState
	for _, c := range checks {
		if c.wait.stop != "" {
			return c.wait
		}
		if waiting.message == "" || c.status.State == "Failed" {
			waiting = c.wait
		}
	}
	return waiting
}

func (c *componentCheck) deployment(controller flux.PlatformComponent, values, deployment kubernetes.Fields) error {
	name := controller.Name
	if deployment == nil {
		c.status.State, c.status.Reason = "Missing", "Deployment absent"
		c.wait = deliveryState{"missing Deployment/" + name + recovery, blocked}
		return nil
	}
	var d appsv1.Deployment
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(deployment, &d); err != nil {
		return fmt.Errorf("cannot verify Deployment/%s, %w", name, observe.ErrRead)
	}
	complete, expired := kubernetes.DeploymentRollout(&d)
	image := child(values, "image")
	want := field(image, "repository") + "@" + field(image, "digest")
	pod := d.Spec.Template.Spec
	switch {
	case expired:
		c.status.State, c.status.Reason = "Failed", "ProgressDeadlineExceeded"
		c.wait = deliveryState{"Deployment/" + name + " rollout failed, progress deadline exceeded" + recovery, failed}
	case !complete || pod.ServiceAccountName != name || len(pod.Containers) != 1 || pod.Containers[0].Name != controller.Chart || pod.Containers[0].Image != want:
		c.status.State, c.status.Reason = "Pending", "waiting for Deployment rollout at the selected image"
		c.wait.message = "waiting for Deployment/" + name + " rollout at the selected image"
	case controller.Chart == coreapi.OperatorPackage && !slices.Equal(pod.Containers[0].Args, []string{coreapi.DefaultWorkloads}):
		c.block("Deployment/" + name + " has unexpected controller or workload namespace arguments")
	}
	return nil
}

// Pod observations supplement Flux status. A failed diagnostic read cannot
// establish absence or change the convergence decision.
func (k client) podDiagnostics(ctx context.Context, components []flux.PlatformComponent, checks []componentCheck) {
	var spaces []string
	for i, c := range checks {
		if c.wait.stop == "" && (c.status.State == "Pending" || c.status.State == "Failed") && !slices.Contains(spaces, components[i].Namespace) {
			spaces = append(spaces, components[i].Namespace)
		}
	}
	_ = kubernetes.Parallel(ctx, len(spaces), func(i int) error {
		ns := spaces[i]
		pods, err := k.list(ctx, "v1", "Pod", "/api/v1/namespaces/"+ns+"/pods")
		if err != nil {
			return nil
		}
		for _, pod := range pods {
			account := field(pod, "spec", "serviceAccountName")
			for j, component := range components {
				if component.Namespace == ns && component.Name == account {
					checks[j].pod(pod)
				}
			}
		}
		return nil
	})
}

func (c *componentCheck) pod(pod kubernetes.Fields) {
	if c.wait.stop != "" || c.wait.message == "" || c.status.State == "Missing" || child(pod, "metadata")["deletionTimestamp"] != nil {
		return
	}
	scheduled := condition(pod, "PodScheduled")
	if scheduled["status"] == "False" && scheduled["reason"] == "Unschedulable" {
		reason := "pod cannot be scheduled"
		if strings.Contains(field(scheduled, "message"), "Insufficient memory") {
			reason = "insufficient schedulable memory"
		}
		c.status.State, c.status.Reason = "Blocked", reason
		c.wait = deliveryState{"Deployment/" + c.status.Name + " · " + reason, blocked}
		return
	}
	statuses, _ := child(pod, "status")["containerStatuses"].([]any)
	for _, raw := range statuses {
		container, _ := raw.(kubernetes.Fields)
		reason := field(container, "state", "waiting", "reason")
		switch reason {
		case "ImagePullBackOff", "ErrImagePull", "CrashLoopBackOff", "CreateContainerConfigError", "CreateContainerError":
			c.status.Reason = reason
			return
		}
	}
}
