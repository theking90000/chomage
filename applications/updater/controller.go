package main

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/Masterminds/semver/v3"
	"golang.org/x/sync/errgroup"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/integrations/flux/source"
)

type controller struct {
	client.Client
	live           client.Reader
	metadata       func(context.Context, coreapi.Registry, coreapi.Application, bool, string, []byte) (string, error)
	verifyPlatform func(context.Context, coreapi.Registry, coreapi.Application, string, []byte) error
}

type target struct {
	app, registry *object
	images        []*object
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
	return o.GetDeletionTimestamp() == nil && source.SyncedBy(o.Object, coreapi.PlatformName, coreapi.DefaultSync)
}

func (c controller) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	policy := resource("UpdatePolicy")
	if err := c.live.Get(ctx, req.NamespacedName, policy); err != nil {
		if client.IgnoreNotFound(err) != nil {
			return ctrl.Result{}, errors.New("cannot read UpdatePolicy")
		}
		return ctrl.Result{}, nil
	}
	if !synced(policy) || policy.GetUID() == "" {
		return ctrl.Result{}, nil
	}
	var p updaterapi.UpdatePolicy
	spec, _ := policy.Object["spec"].(fields)
	if runtime.DefaultUnstructuredConverter.FromUnstructuredWithValidation(spec, &p, true) != nil || p.Validate() != nil {
		return ctrl.Result{}, c.status(ctx, policy, nil)
	}
	var approved core.ConfigMap
	key := client.ObjectKey{Namespace: req.Namespace, Name: coreapi.RegistryApprovals}
	approvalErr := c.live.Get(ctx, key, &approved)
	// A broken registry or stalled rollout cannot prevent other discoveries.
	results := make([]observation, len(p.Applications))
	targets := make([]target, len(results))
	var observations errgroup.Group
	observations.SetLimit(4)
	for i, name := range p.Applications {
		observations.Go(func() error {
			targets[i] = target{app: resource("Application"), registry: resource("Registry")}
			results[i] = c.observe(ctx, policy, p, name, &targets[i], &approved, approvalErr)
			return nil
		})
	}
	_ = observations.Wait()
	if err := c.pruneImages(ctx, policy, results); err != nil {
		return ctrl.Result{}, err
	}
	interval, _ := time.ParseDuration(p.Interval)
	for i, result := range results {
		if p.Mode == "Automatic" && result.Reason == "UpdateAvailable" {
			results[i] = c.publish(ctx, policy, targets[i], &approved, result)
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

func (c controller) observe(ctx context.Context, policy *object, p updaterapi.UpdatePolicy, name string, t *target, approved *core.ConfigMap, approvalErr error) observation {
	key := client.ObjectKey{Namespace: policy.GetNamespace(), Name: name}
	app, registry := t.app, t.registry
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
	if !p.AllowsNamespace(a.Namespace) {
		return result.with("False", "InvalidPolicy", "Use Notify for an isolated Application")
	}
	current, err := semver.StrictNewVersion(a.Version)
	if err != nil || !coreapi.ValidApplication(name, a.Package, a.Version) || a.Digest != "" && !coreapi.Digest(a.Digest) ||
		name == coreapi.PlatformName && !a.ValidPlatform() {
		return result.with(source.ConditionFor("InvalidApplication", ""))
	}
	result.CurrentVersion, result.CurrentDigest = a.Version, a.Digest
	key.Name = a.Package.Registry
	if err := c.live.Get(ctx, key, registry); apierrors.IsNotFound(err) {
		return result.with(source.ConditionFor("RegistryNotFound", key.Name))
	} else if err != nil {
		return result.with(source.ConditionFor("RegistryReadFailed", key.Name))
	}
	r, user, token, reason := c.registryAccess(ctx, registry, approved, approvalErr)
	defer clear(token)
	if reason != "RegistryApproved" {
		return result.with(source.ConditionFor(reason, key.Name))
	}
	path, ok := r.Path(a.Package)
	if !ok {
		return result.with(source.ConditionFor("InvalidPackage", key.Name))
	}
	var secret string
	if r.Credential != "" {
		secret = coreapi.ChartSecret(key.Name)
	}
	t.images = imageChildren(policy, p, name, path, secret, current)
	result = c.reflectImages(ctx, policy, t.images, result)
	if result.Reason != "" {
		return result
	}
	ref, _, _ := unstructured.NestedMap(t.images[1].Object, "status", "latestRef")
	tag, _ := ref["tag"].(string)
	digest, _ := ref["digest"].(string)
	if ref["name"] != path || !coreapi.Digest(digest) || tag == "" || p.Track.Tag != "" && tag != p.Track.Tag {
		return result.with("Unknown", "SelectionPending", "Waiting for a matching Flux image reference and digest")
	}
	if digest == a.Digest && (p.Track.Tag != "" || tag == a.Version) {
		return result.with("True", "UpToDate", "The declared version and digest match the selected artifact")
	}

	// Only read metadata at the immutable digest Flux selected. A branch
	// can publish several digests at one version or advance both at once.
	pin := a
	pin.Digest = digest
	platform := name == coreapi.PlatformName
	pin.Version, err = c.metadata(ctx, r, pin, platform, user, token)
	if err != nil {
		return result.with("False", "MetadataUnavailable", "Check the selected artifact type, metadata and registry access")
	}
	version, err := semver.StrictNewVersion(pin.Version)
	if err != nil || !coreapi.ValidApplication(name, a.Package, pin.Version) ||
		p.Track.Tag == "" && (tag != pin.Version || version.Prerelease() != "") {
		return result.with("False", "InvalidArtifact", "Check the selected release version and tag")
	}
	result.AvailableVersion, result.AvailableDigest = pin.Version, pin.Digest
	if version.LessThan(current) {
		return result.with("False", "Downgrade", "The selected version is older than the declared pin")
	}
	if p.Track.Tag == "" && pin.Version == a.Version && a.Digest != "" {
		return result.with("False", "DigestChanged", "The pinned stable version was republished with a different digest")
	}
	if p.Mode == "Automatic" {
		state, _, message := source.ApplicationStatus(app.Object)
		switch state {
		case "Ready":
			// Self-update can activate this pin without CLI preflight.
			if platform && c.verifyPlatform(ctx, r, pin, user, token) != nil {
				return result.with("False", "BundleUnverified", "Check the selected platform bundle and registry access")
			}
		case "Failed", "Blocked":
			return result.with("False", "ApplicationNotReady", message)
		case "Progressing":
			return result.with("Unknown", "ApplicationProgressing", message)
		default:
			return result.with("Unknown", "ApplicationUnknown", message)
		}
	}
	return result.with("True", "UpdateAvailable", "A new pin is available for review")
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
