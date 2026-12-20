package main

import (
	"context"
	"errors"
	"reflect"
	"time"

	"golang.org/x/sync/errgroup"
	core "k8s.io/api/core/v1"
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
	Name             string `json:"name"`
	CurrentVersion   string `json:"currentVersion,omitempty"`
	CurrentDigest    string `json:"currentDigest,omitempty"`
	AvailableVersion string `json:"availableVersion,omitempty"`
	AvailableDigest  string `json:"availableDigest,omitempty"`
	Reason           string `json:"reason"`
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
	verified := c.live.Get(ctx, key, &approved) == nil && approved.DeletionTimestamp == nil &&
		approved.Labels["chomage.dev/owner"] == "bootstrap" && intent.UUID(approved.Labels["chomage.dev/instance"])
	// A broken registry or stalled rollout cannot prevent other discoveries.
	results := make([]observation, len(p.Applications))
	apps := make([]*object, len(results))
	registries := make([]*object, len(results))
	var reads errgroup.Group
	reads.SetLimit(4)
	for i, name := range p.Applications {
		if !verified {
			results[i] = observation{Name: name, Reason: "RegistryUnapproved"}
			continue
		}
		reads.Go(func() error {
			apps[i], registries[i] = resource("Application"), resource("Registry")
			results[i] = c.observe(ctx, name, p.Track, apps[i], registries[i], &approved)
			return nil
		})
	}
	_ = reads.Wait()
	interval, _ := time.ParseDuration(p.Interval)
	for i, result := range results {
		if p.Mode == "Automatic" && result.Reason == "UpdateAvailable" {
			if source.Health(apps[i].Object) != source.Ready {
				results[i].Reason = "ApplicationNotReady"
			} else {
				results[i].Reason = c.publish(ctx, policy, apps[i], registries[i], &approved, result)
			}
		}
		switch results[i].Reason {
		case "UpToDate", "UpdateAvailable", "ApplicationNotReady", "Published":
		default:
			interval = min(interval, time.Minute)
		}
	}
	return ctrl.Result{RequeueAfter: interval}, c.status(ctx, policy, results)
}

func (c controller) observe(ctx context.Context, name string, track intent.UpdateTrack, app, registry *object, approved *core.ConfigMap) observation {
	result := observation{Name: name, Reason: "ApplicationUnavailable"}
	key := client.ObjectKey{Namespace: approved.Namespace, Name: name}
	if c.live.Get(ctx, key, app) != nil || !synced(app) {
		return result
	}
	a := source.Application(app.Object)
	if !intent.ValidApplication(name, a.Package, a.Version) || a.Digest != "" && !intent.Digest(a.Digest) ||
		name == intent.PlatformName && !a.ValidPlatform() {
		return result
	}
	result.CurrentVersion, result.CurrentDigest = a.Version, a.Digest
	result.Reason = "RegistryUnapproved"
	key.Name = a.Package.Registry
	if c.live.Get(ctx, key, registry) != nil || !synced(registry) {
		return result
	}
	spec, _ := registry.Object["spec"].(fields)
	var r intent.Registry
	r.Repository, _ = spec["repository"].(string)
	r.Credential, _ = spec["credential"].(string)
	if spec["credential"] != nil && r.Credential == "" || !intent.ApprovedRegistry(approved.Data, key.Name, r) {
		return result
	}
	var user string
	var token []byte
	if r.Credential != "" {
		result.Reason = "CredentialsUnavailable"
		key.Name = intent.ChartSecret(key.Name)
		var secret core.Secret
		if c.live.Get(ctx, key, &secret) != nil || secret.DeletionTimestamp != nil ||
			secret.Labels["chomage.dev/owner"] != "bootstrap" ||
			secret.Labels["chomage.dev/instance"] != approved.Labels["chomage.dev/instance"] ||
			secret.Labels[intent.RegistryCredentialLabel] != r.Credential || secret.Type != core.SecretTypeDockerConfigJson {
			return result
		}
		var ok bool
		user, token, ok = intent.DecodeRegistryLogin(secret.Data[core.DockerConfigJsonKey], r.Host())
		if !ok {
			return result
		}
		defer clear(token)
	}
	candidate, err := c.selectArtifact(ctx, r, a, track, name == intent.PlatformName, user, token)
	switch {
	case err != nil:
		result.Reason = "DiscoveryFailed"
	case candidate.Version == a.Version && candidate.Digest == a.Digest:
		result.Reason = "UpToDate"
	case !intent.Digest(candidate.Digest) || !intent.ValidApplication(name, a.Package, candidate.Version):
		result.Reason = "InvalidArtifact"
	default:
		result.Reason = "UpdateAvailable"
		result.AvailableVersion, result.AvailableDigest = candidate.Version, candidate.Digest
	}
	return result
}

func (c controller) status(ctx context.Context, policy *object, results []observation) error {
	raw, _ := policy.Object["status"].(fields)
	var state policyStatus
	if runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &state) != nil {
		return errors.New("invalid policy status")
	}
	state.ObservedGeneration, state.Applications = policy.GetGeneration(), results
	condition := metav1.Condition{Type: "Ready", ObservedGeneration: state.ObservedGeneration, Status: metav1.ConditionTrue, Reason: "Checked"}
	if len(results) == 0 {
		condition.Status, condition.Reason = metav1.ConditionFalse, "InvalidPolicy"
	}
	for _, app := range results {
		switch app.Reason {
		case "UpdateAvailable", "UpToDate", "Published":
		default:
			condition.Status, condition.Reason = metav1.ConditionFalse, "UpdateBlocked"
			condition.Message = "Check status.applications for blocked updates"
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
