package delivery

import (
	"context"
	"fmt"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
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
	g := k.config.GitOps
	cluster := kubernetes.Resource(intent.LocalAPIVersion, "Cluster", g.WorkloadNamespace, k.config.Cluster.Name, nil)
	clusters, err := k.list(ctx, cluster.APIVersion, cluster.Kind, collection(cluster))
	if err != nil {
		return nil, deliveryState{}, fmt.Errorf("cannot observe the live Cluster for platform delegation, %w", observe.ErrRead)
	}
	if len(clusters) != 1 || !sameObject(cluster, clusters[0]) || !fluxsource.SyncedBy(clusters[0], flux.Binding, g.SyncNamespace) {
		return nil, deliveryState{"expected one active Git-managed Cluster, check the instance Kustomization", blocked}, nil
	}
	syncNS, enabled, valid := fluxsource.Delegation(clusters[0])
	if !valid || syncNS != g.SyncNamespace || enabled != k.config.Cluster.Operator.SelfUpdate {
		return nil, deliveryState{"stale Cluster self-update delegation, check the applied Git revision", blocked}, nil
	}
	app, err := k.get(ctx, kubernetes.Resource(intent.LocalAPIVersion, "Application", g.WorkloadNamespace, intent.PlatformName, nil))
	if err != nil {
		return nil, deliveryState{}, fmt.Errorf("cannot observe the live platform Application, %w", observe.ErrRead)
	}
	want := k.config.Applications[intent.PlatformName]
	got := fluxsource.Application(app)
	if !fluxsource.SyncedBy(app, flux.Binding, g.SyncNamespace) || !got.ValidPlatform() || got.Digest != want.Digest || got.Version != want.Version {
		return nil, deliveryState{message: "waiting for Git to publish the declared Application/chomage in Kubernetes"}, nil
	}
	return app, deliveryState{}, nil
}

func (k client) delegatedStatus(ctx context.Context, app kubernetes.Fields, selected bool) (deliveryState, error) {
	if !selected {
		deployment, err := k.get(ctx, kubernetes.Resource("apps/v1", "Deployment", intent.OperatorNamespace, flux.Operator, nil))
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
	if health == fluxsource.Failed {
		return deliveryState{"operator refused the platform declaration or source ownership, inspect Application/chomage" + recovery, blocked}, nil
	}
	switch field(ready, "reason") {
	case "SourcePatchRejected":
		return deliveryState{message: "platform digest patch rejected, check for concurrent source changes and the admission policy" + recovery}, nil
	case "BootstrapManaged", "AwaitingDelegation":
		// The operator may still be observing the grant just applied by bootstrap.
		return deliveryState{message: "self-update delegation unavailable, check the operator RoleBinding and admission policy" + recovery}, nil
	case "SourceReconciled":
		if selected && health == fluxsource.Ready {
			return deliveryState{}, nil
		}
	case "WaitingForGit", "ClusterNotReady":
		return deliveryState{message: "waiting for the operator to observe the applied Git revision and Cluster"}, nil
	case "Terminating", "SourceMissing":
		return deliveryState{message: "waiting for the operator to observe the platform source"}, nil
	default:
		return deliveryState{"operator could not confirm the platform source, inspect Application/chomage", unknown}, nil
	}
	if !selected {
		return deliveryState{message: "waiting for the operator to select the Git bundle digest" + recovery}, nil
	}
	return deliveryState{message: "waiting for the operator to verify the selected digest" + recovery}, nil
}

// The platform Kustomization waits for both releases. During a health wait
// the attempted revision advances before the applied revision. Inspect the
// children in that window to expose the cause of the wait.
func (k client) bundleStatus(ctx context.Context, source, sync kubernetes.Fields) (deliveryState, error) {
	if !current(source, "OCIRepository", "") {
		return fluxWait(source, "the pinned Chomage OCI artifact"), nil
	}
	revision := field(source, "status", "artifact", "revision")
	applied := current(sync, "Kustomization", revision)
	if !applied {
		ready := condition(sync, "Ready")
		if field(sync, "status", "lastAttemptedRevision") != revision ||
			ready["status"] == "False" && ready["reason"] != "HealthCheckFailed" {
			return fluxWait(sync, platformSync), nil
		}
	}
	const ns = intent.OperatorNamespace
	var operator kubernetes.Fields
	for _, component := range []struct{ space, name, installer string }{{flux.CRDs, flux.CRDs, flux.CRDInstaller}, {ns, flux.Operator, flux.OperatorInstaller}} {
		name, space := component.name, component.space
		objects := []kubernetes.Object{
			kubernetes.Resource("source.toolkit.fluxcd.io/v1", "OCIRepository", space, name, nil),
			kubernetes.Resource("helm.toolkit.fluxcd.io/v2", "HelmRelease", space, name, nil),
		}
		live, err := k.readAll(ctx, objects)
		if err != nil {
			return deliveryState{}, err
		}
		chart, release := live[0], live[1]
		if chart == nil && !applied {
			return deliveryState{message: "waiting for " + platformSync}, nil
		}
		if chart != nil && !fluxsource.SyncedBy(chart, intent.PlatformSource, ns) {
			return deliveryState{"unverified Flux ownership of OCIRepository/" + name, blocked}, nil
		}
		if !current(chart, "OCIRepository", "") || child(chart, "spec")["suspend"] == true {
			return fluxWait(chart, name+" chart artifact"), nil
		}
		pin := field(chart, "spec", "ref", "digest")
		ref := child(child(release, "spec"), "chartRef")
		if release != nil && (!fluxsource.SyncedBy(release, intent.PlatformSource, ns) || field(release, "spec", "serviceAccountName") != component.installer ||
			ref["kind"] != "OCIRepository" || ref["name"] != name || ref["namespace"] != nil && ref["namespace"] != space) {
			return deliveryState{"unverified Flux ownership, installer or chart for HelmRelease/" + name, blocked}, nil
		}
		if child(release, "spec")["suspend"] == true || !current(release, "HelmRelease", pin) {
			state := fluxWait(release, "HelmRelease/"+name+" at the selected chart digest")
			if name == flux.Operator && state.stop == "" {
				state = k.scheduling(ctx, state)
			}
			return state, nil
		}
		operator = release
	}
	if !applied {
		return fluxWait(sync, platformSync), nil
	}
	return k.rollout(ctx, operator)
}

func (k client) rollout(ctx context.Context, release kubernetes.Fields) (deliveryState, error) {
	image := child(child(child(release, "spec"), "values"), "image")
	digest := field(image, "digest")
	want := field(image, "repository") + "@" + digest
	objects := []kubernetes.Object{
		kubernetes.Resource("apps/v1", "Deployment", intent.OperatorNamespace, flux.Operator, nil),
		kubernetes.Resource("apps/v1", "Deployment", intent.OperatorNamespace, flux.Operator+"-network", nil),
	}
	deployments, err := k.readAll(ctx, objects)
	if err != nil {
		return deliveryState{}, err
	}
	for i, account := range []string{flux.Operator, flux.NetworkController} {
		name, deployment := objects[i].Metadata.Name, deployments[i]
		if deployment == nil {
			return deliveryState{"operator unavailable, missing Deployment/" + name + recovery, blocked}, nil
		}
		spec, status := child(deployment, "spec"), child(deployment, "status")
		pod := child(child(spec, "template"), "spec")
		containers, _ := pod["containers"].([]any)
		var container kubernetes.Fields
		if len(containers) == 1 {
			container, _ = containers[0].(kubernetes.Fields)
		}
		gen, _ := child(deployment, "metadata")["generation"].(float64)
		replicas, _ := spec["replicas"].(float64)
		progress := condition(deployment, "Progressing")
		if gen > 0 && status["observedGeneration"] == gen && progress["status"] == "False" && progress["reason"] == "ProgressDeadlineExceeded" {
			return deliveryState{"Deployment/" + name + " rollout failed, progress deadline exceeded" + recovery, failed}, nil
		}
		if gen < 1 || status["observedGeneration"] != gen || pod["serviceAccountName"] != account || !intent.Digest(digest) ||
			container["name"] != "operator" || container["image"] != want || replicas < 1 || status["replicas"] != replicas ||
			status["readyReplicas"] != replicas || status["updatedReplicas"] != replicas || status["availableReplicas"] != replicas ||
			status["unavailableReplicas"] != nil && status["unavailableReplicas"] != float64(0) {
			return k.scheduling(ctx, deliveryState{message: "waiting for Deployment/" + name + " rollout at the selected image"}), nil
		}
	}
	return deliveryState{}, nil
}

func (k client) scheduling(ctx context.Context, state deliveryState) deliveryState {
	pods, err := k.list(ctx, "v1", "Pod", "/api/v1/namespaces/"+intent.OperatorNamespace+"/pods")
	if err != nil {
		return state
	}
	for _, pod := range pods {
		account := field(pod, "spec", "serviceAccountName")
		if account != flux.Operator && account != flux.NetworkController {
			continue
		}
		scheduled := condition(pod, "PodScheduled")
		if scheduled["status"] == "False" && scheduled["reason"] == "Unschedulable" {
			if strings.Contains(field(scheduled, "message"), "Insufficient memory") {
				return deliveryState{state.message + ", insufficient schedulable memory", blocked}
			}
			return deliveryState{state.message + ", pod cannot be scheduled", blocked}
		}
	}
	return state
}
