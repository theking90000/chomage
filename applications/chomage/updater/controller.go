package main

import (
	"context"
	"errors"
	"reflect"
	"time"

	"golang.org/x/sync/errgroup"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/flux/source"
)

type controller struct {
	client.Client
	live           client.Reader
	selectArtifact func(context.Context, intent.Registry, intent.Application, intent.UpdateTrack, bool, string, []byte) (intent.Application, error)
}

type observation struct {
	Name             string                 `json:"name"`
	CurrentVersion   string                 `json:"currentVersion,omitempty"`
	CurrentDigest    string                 `json:"currentDigest,omitempty"`
	AvailableVersion string                 `json:"availableVersion,omitempty"`
	AvailableDigest  string                 `json:"availableDigest,omitempty"`
	Status           metav1.ConditionStatus `json:"status"`
	Reason           string                 `json:"reason"`
	Message          string                 `json:"message"`
}

func (o observation) with(status, reason, message string) observation {
	o.Status, o.Reason, o.Message = metav1.ConditionStatus(status), reason, message
	return o
}

type policyStatus struct {
	ObservedGeneration int64              `json:"observedGeneration"`
	Applications       []observation      `json:"applications,omitempty"`
	Conditions         []metav1.Condition `json:"conditions"`
}

func synced(o *object) bool {
	return o.GetDeletionTimestamp() == nil && source.SyncedBy(o.Object, intent.PlatformName, intent.DefaultSync)
}

func (c controller) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	policy := resource("UpdatePolicy")
	if err := c.live.Get(ctx, req.NamespacedName, policy); err != nil {
		if client.IgnoreNotFound(err) != nil {
			return ctrl.Result{}, errors.New("cannot read UpdatePolicy")
		}
		return ctrl.Result{}, nil
	}
	if !synced(policy) {
		return ctrl.Result{}, nil
	}
	var p intent.UpdatePolicy
	spec, _ := policy.Object["spec"].(fields)
	if runtime.DefaultUnstructuredConverter.FromUnstructuredWithValidation(spec, &p, true) != nil || p.Validate() != nil {
		return ctrl.Result{}, c.status(ctx, policy, nil)
	}
	var approved core.ConfigMap
	key := client.ObjectKey{Namespace: req.Namespace, Name: intent.RegistryApprovals}
	approvalErr := c.live.Get(ctx, key, &approved)
	// A broken registry or stalled rollout cannot prevent other discoveries.
	results := make([]observation, len(p.Applications))
	apps := make([]*object, len(results))
	registries := make([]*object, len(results))
	var reads errgroup.Group
	reads.SetLimit(4)
	for i, name := range p.Applications {
		reads.Go(func() error {
			apps[i], registries[i] = resource("Application"), resource("Registry")
			target := client.ObjectKey{Namespace: req.Namespace, Name: name}
			results[i] = c.observe(ctx, target, p.Track, apps[i], registries[i], &approved, approvalErr)
			return nil
		})
	}
	_ = reads.Wait()
	interval, _ := time.ParseDuration(p.Interval)
	for i, result := range results {
		if p.Mode == "Automatic" && result.Reason == "UpdateAvailable" {
			state, _, message := source.ApplicationStatus(apps[i].Object)
			if state == "Ready" {
				results[i] = c.publish(ctx, policy, apps[i], registries[i], &approved, result)
			} else {
				switch state {
				case "Failed", "Blocked":
					results[i] = result.with("False", "ApplicationNotReady", message)
				case "Progressing":
					results[i] = result.with("Unknown", "ApplicationProgressing", message)
				default:
					results[i] = result.with("Unknown", "ApplicationUnknown", message)
				}
			}
		}
		// Application changes already enqueue the policy. Avoid repeatedly
		// fetching artifacts just because a deployment takes time.
		switch results[i].Reason {
		case "UpToDate", "UpdateAvailable", "Published", "ApplicationProgressing", "ApplicationNotReady", "ApplicationUnknown":
		default:
			interval = min(interval, time.Minute)
		}
	}
	return ctrl.Result{RequeueAfter: interval}, c.status(ctx, policy, results)
}

func (c controller) observe(ctx context.Context, key client.ObjectKey, track intent.UpdateTrack, app, registry *object, approved *core.ConfigMap, approvalErr error) observation {
	name := key.Name
	result := observation{Name: name}
	if err := c.live.Get(ctx, key, app); apierrors.IsNotFound(err) {
		return result.with("False", "ApplicationMissing", "Check the target name and Flux synchronization")
	} else if err != nil {
		return result.with("Unknown", "ApplicationReadFailed", "Could not read the Application. Retrying")
	}
	if !synced(app) {
		return result.with("False", "ApplicationUnavailable", "Check that Flux manages the active Application")
	}
	a := source.Application(app.Object)
	if !intent.ValidApplication(name, a.Package, a.Version) || a.Digest != "" && !intent.Digest(a.Digest) ||
		name == intent.PlatformName && !a.ValidPlatform() {
		return result.with(source.ConditionFor("InvalidApplication", ""))
	}
	result.CurrentVersion, result.CurrentDigest = a.Version, a.Digest
	key.Name = a.Package.Registry
	if err := c.live.Get(ctx, key, registry); apierrors.IsNotFound(err) {
		return result.with(source.ConditionFor("RegistryNotFound", key.Name))
	} else if err != nil {
		return result.with(source.ConditionFor("RegistryReadFailed", key.Name))
	}
	if !synced(registry) {
		return result.with(source.ConditionFor("RegistryOwnershipConflict", key.Name))
	}
	spec, _ := registry.Object["spec"].(fields)
	var r intent.Registry
	r.Repository, _ = spec["repository"].(string)
	r.Credential, _ = spec["credential"].(string)
	if !r.Valid() || spec["credential"] != nil && r.Credential == "" {
		return result.with(source.ConditionFor("RegistryInvalid", key.Name))
	}
	if _, ok := r.Path(a.Package); !ok {
		return result.with(source.ConditionFor("InvalidPackage", key.Name))
	}
	if status, reason, message := source.RegistryApproval(approved, approvalErr, key.Name, r); status != "True" {
		return result.with(status, reason, message)
	}
	var user string
	var token []byte
	if r.Credential != "" {
		key.Name = intent.ChartSecret(key.Name)
		var secret core.Secret
		err := c.live.Get(ctx, key, &secret)
		if apierrors.IsNotFound(err) {
			return result.with(source.ConditionFor("CredentialsMissing", a.Package.Registry))
		}
		if err != nil {
			return result.with(source.ConditionFor("CredentialsReadFailed", a.Package.Registry))
		}
		if secret.DeletionTimestamp != nil ||
			secret.Labels["chomage.dev/owner"] != "bootstrap" ||
			secret.Labels["chomage.dev/instance"] != approved.Labels["chomage.dev/instance"] ||
			secret.Labels[intent.RegistryCredentialLabel] != r.Credential || secret.Type != core.SecretTypeDockerConfigJson {
			return result.with(source.ConditionFor("CredentialsInvalid", a.Package.Registry))
		}
		var ok bool
		user, token, ok = intent.DecodeRegistryLogin(secret.Data[core.DockerConfigJsonKey], r.Host())
		if !ok {
			return result.with(source.ConditionFor("CredentialsInvalid", a.Package.Registry))
		}
		defer clear(token)
	}
	candidate, err := c.selectArtifact(ctx, r, a, track, name == intent.PlatformName, user, token)
	switch {
	case err != nil:
		return result.with("False", "DiscoveryFailed", "Check artifact availability, registry access and the update track")
	case candidate.Version == a.Version && candidate.Digest == a.Digest:
		return result.with("True", "UpToDate", "The declared version and digest match the selected artifact")
	case !intent.Digest(candidate.Digest) || !intent.ValidApplication(name, a.Package, candidate.Version):
		return result.with("False", "InvalidArtifact", "Check the published artifact version and digest")
	default:
		result.AvailableVersion, result.AvailableDigest = candidate.Version, candidate.Digest
		return result.with("True", "UpdateAvailable", "A new pin is available for review")
	}
}

func (c controller) status(ctx context.Context, policy *object, results []observation) error {
	raw, _ := policy.Object["status"].(fields)
	var state policyStatus
	if runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &state) != nil {
		return errors.New("invalid policy status")
	}
	state.ObservedGeneration, state.Applications = policy.GetGeneration(), results
	condition := metav1.Condition{
		Type: "Ready", ObservedGeneration: state.ObservedGeneration, Status: metav1.ConditionTrue,
		Reason: "Checked", Message: "All targets checked. See status.applications for results",
	}
	if len(results) == 0 {
		condition.Status, condition.Reason = metav1.ConditionFalse, "InvalidPolicy"
		condition.Message = "Check the target Applications, mode, track and interval"
	}
	// A confirmed blocker takes priority over an incomplete observation.
	// Keep every target's result, including available pins, in the same snapshot.
	for _, app := range results {
		if app.Status == metav1.ConditionTrue || app.Status == condition.Status {
			continue
		}
		condition.Status, condition.Reason = app.Status, app.Reason
		condition.Message = "Application/" + app.Name + " · " + app.Message
		if app.Status == metav1.ConditionFalse {
			break
		}
	}
	meta.SetStatusCondition(&state.Conditions, condition)
	next, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&state)
	if err != nil {
		return errors.New("cannot encode policy status")
	}
	if !reflect.DeepEqual(next, raw) {
		policy.Object["status"] = next
		if c.Status().Update(ctx, policy) != nil {
			return errors.New("cannot write policy status")
		}
	}
	return nil
}
