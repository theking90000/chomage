package delivery

import (
	"context"
	"errors"
	"fmt"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
	fluxsource "github.com/theking90000/chomage/integrations/flux/source"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func current(live kubernetes.Fields, kind, revision string) bool {
	if !fluxsource.ReconciliationEnabled(child(live, "spec")) {
		return false
	}
	status := child(live, "status")
	// Flux does not publish an index for an OCI HelmRepository. The pinned
	// CRD may supply only its unobserved generation sentinel on admission.
	if kind == "HelmRepository" && field(live, "spec", "type") == "oci" {
		return live["status"] == nil || status != nil && (len(status) == 0 || len(status) == 1 && status["observedGeneration"] == float64(-1))
	}
	if fluxsource.Health(live) != fluxsource.Ready {
		return false
	}
	switch kind {
	case "GitRepository":
		return revision != "" && field(status, "artifact", "revision") == revision
	case "OCIRepository", "Kustomization":
		if kind == "OCIRepository" {
			revision = field(live, "spec", "ref", "digest")
		}
		return fluxsource.RevisionMatches(live, kind, revision)
	case "HelmRelease":
		return intent.Digest(revision) && field(status, "lastAttemptedRevisionDigest") == revision
	case "HelmRepository":
		return field(live, "spec", "type") == "default" && intent.Digest(field(status, "artifact", "revision"))
	default:
		return false
	}
}

func (k client) fluxRevision(oid string) string {
	algorithm := "sha1"
	if len(oid) == 64 {
		algorithm = "sha256"
	}
	return k.config.GitOps.Branch + "@" + algorithm + ":" + oid
}

func (k client) postconditions(ctx context.Context, oid string) (string, error) {
	if oid == "" || oid != k.revision {
		return "", errors.New("changed binding revision")
	}
	if err := k.checkUID(ctx); err != nil {
		return "", err
	}
	state, err := k.verifyObserved(ctx, k.desired(), nil)
	if err != nil {
		return "", err
	}
	return state.progress()
}

type stopCode string

const (
	failed  stopCode = "failed"
	blocked stopCode = "blocked"
	unknown stopCode = "unknown"
)

type deliveryState struct {
	message string
	stop    stopCode
}

func (s deliveryState) Error() string { return s.message }

// Only a dependency that can still make progress belongs in Result.Pending.
func (s deliveryState) progress() (string, error) {
	if s.stop != "" {
		return "", s
	}
	return s.message, nil
}

// BlockerCode keeps explicit failures distinct from unavailable observations
// and refusals without interpreting diagnostic text.
func BlockerCode(err error) string {
	if s, ok := errors.AsType[deliveryState](err); ok {
		return string(s.stop)
	}
	if errors.Is(err, observe.ErrRead) || errors.Is(err, errRequest) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return string(unknown)
	}
	return string(blocked)
}

// An unchanged plan already has the full inventory and binding checks.
func (k client) verifyObserved(ctx context.Context, objects []kubernetes.Object, observed []kubernetes.Fields) (deliveryState, error) {
	if observed == nil {
		var err error
		observed, err = k.readAll(ctx, objects)
		if err != nil {
			return deliveryState{}, err
		}
		if err := k.guardBindings(ctx, nil); err != nil {
			return deliveryState{}, err
		}
	}
	state, err := k.readiness(ctx, objects, observed, false)
	if err != nil {
		return deliveryState{}, err
	}
	return state, k.checkUID(ctx)
}

// Check the entire ownership boundary even if a dependency is pending.
// Select the first unmet dependency independently of manifest order.
func (k client) readiness(ctx context.Context, objects []kubernetes.Object, observed []kubernetes.Fields, beforeGrant bool) (deliveryState, error) {
	var git, instance, source, schemas, platform, pendingChart kubernetes.Fields
	for i, o := range objects {
		live := observed[i]
		if k.uids[key(o)] != field(live, "metadata", "uid") {
			return deliveryState{}, errConcurrent
		}
		change, err := compareObject(k.config, o, live)
		if err != nil {
			return deliveryState{}, err
		}
		if change != nil {
			return deliveryState{}, fmt.Errorf("binding changed during verification, inspect %s %s", o.Kind, o.Metadata.Name)
		}
		switch o.Kind {
		case "GitRepository":
			git = live
		case "HelmRepository":
			if pendingChart == nil && !current(live, o.Kind, "") {
				pendingChart = live
			}
		case "OCIRepository":
			source = live
		case "Kustomization":
			switch o.Metadata.Name {
			case intent.CRDSource:
				schemas = live
			case intent.PlatformSource:
				platform = live
			default:
				instance = live
			}
		}
	}
	revision := k.fluxRevision(k.revision)
	if !current(git, "GitRepository", revision) {
		return fluxWait(git, "", "GitRepository fetch of the published revision"), nil
	}
	pin := k.config.Applications[intent.PlatformName].Digest
	selected := field(source, "spec", "ref", "digest") == pin
	// On a fresh install the Git sync can itself be waiting for CRDs.
	// An existing delegated pin, however, cannot advance before Git applies.
	gitApplied := current(instance, "Kustomization", revision)
	if beforeGrant && gitApplied {
		// The dispatch check verifies both live declarations and admission.
		// Never wait for operator action before granting that same authority.
		return deliveryState{}, nil
	}
	if source != nil && selected {
		if state, err := k.bundleStatus(ctx, source, schemas, platform); err != nil || state.message != "" {
			return state, err
		}
	}
	if instance != nil && !gitApplied {
		return fluxWait(instance, revision, "instance Kustomization at the published Git revision"), nil
	}
	if source != nil {
		app, state, err := k.liveDeclarations(ctx)
		if err != nil || state.message != "" {
			return state, err
		}
		if k.config.Cluster.Operator.SelfUpdate {
			if state, err := k.delegatedStatus(ctx, app, selected); err != nil || state.message != "" {
				return state, err
			}
		}
	}
	if pendingChart != nil {
		return fluxWait(pendingChart, "", "the trusted Helm repository index"), nil
	}
	return deliveryState{}, nil
}

// Never echo arbitrary condition messages, chart values or container logs.
func condition(live kubernetes.Fields, typ string) kubernetes.Fields {
	conditions, _ := child(live, "status")["conditions"].([]any)
	for _, item := range conditions {
		c, _ := item.(kubernetes.Fields)
		if c["type"] == typ {
			return c
		}
	}
	return nil
}

func fluxWait(live kubernetes.Fields, revision, dependency string) deliveryState {
	if !fluxsource.ReconciliationEnabled(child(live, "spec")) {
		return deliveryState{dependency + " is suspended, inspect spec.suspend before resuming reconciliation", blocked}
	}
	switch fluxsource.HealthAtRevision(live, revision) {
	case fluxsource.Stalled:
		return deliveryState{dependency + " stalled, inspect Flux conditions and rerun chomage", failed}
	case fluxsource.Failed:
		return deliveryState{message: "waiting for Flux to retry " + dependency + " after a failed attempt"}
	}
	return deliveryState{message: "waiting for " + dependency}
}
