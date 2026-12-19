package delivery

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func established(live kubernetes.Fields) bool {
	conditions, _ := child(live, "status")["conditions"].([]any)
	for _, item := range conditions {
		condition, _ := item.(map[string]any)
		if condition["type"] == "Established" && condition["status"] == "True" {
			return true
		}
	}
	return false
}

func current(live kubernetes.Fields, kind, revision string) bool {
	status := child(live, "status")
	// Flux does not publish an index for an OCI HelmRepository. The pinned
	// CRD may supply only its unobserved generation sentinel on admission.
	if kind == "HelmRepository" && field(live, "spec", "type") == "oci" {
		return live["status"] == nil || status != nil && (len(status) == 0 || len(status) == 1 && status["observedGeneration"] == float64(-1))
	}
	generation, _ := child(live, "metadata")["generation"].(float64)
	if generation < 1 || status["observedGeneration"] != generation {
		return false
	}
	conditions, _ := status["conditions"].([]any)
	seen := map[string]bool{}
	for _, item := range conditions {
		condition, _ := item.(map[string]any)
		typ := field(condition, "type")
		if typ == "" || seen[typ] {
			return false
		}
		seen[typ] = true
		switch typ {
		case "Ready":
			if condition["status"] != "True" || condition["observedGeneration"] != generation {
				return false
			}
		case "Reconciling", "Stalled":
			if condition["status"] != "False" {
				return false
			}
		}
	}
	if !seen["Ready"] {
		return false
	}
	switch kind {
	case "GitRepository":
		return revision != "" && field(status, "artifact", "revision") == revision
	case "Kustomization":
		return revision != "" && field(status, "lastAppliedRevision") == revision &&
			(status["lastAttemptedRevision"] == nil || status["lastAttemptedRevision"] == revision)
	case "OCIRepository":
		pin := field(live, "spec", "ref", "digest")
		got := field(status, "artifact", "revision")
		return intent.Digest(pin) && (got == pin || strings.HasSuffix(got, "@"+pin))
	case "HelmRelease":
		return intent.Digest(revision) && field(status, "lastAttemptedRevisionDigest") == revision
	case "HelmRepository":
		return field(live, "spec", "type") == "default" && intent.Digest(field(status, "artifact", "revision"))
	default:
		return false
	}
}

func chartVersionMatches(release kubernetes.Fields, version, digest string) bool {
	return intent.Digest(digest) && field(release, "status", "lastAttemptedRevision") == version+"+"+strings.TrimPrefix(digest, "sha256:")[:12]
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
	return k.verifyObserved(ctx, k.desired(), nil, nil)
}

// An unchanged plan already has the full inventory and binding checks.
func (k client) verifyObserved(ctx context.Context, objects []kubernetes.Object, observed []kubernetes.Fields, waiting *kubernetes.Object) (string, error) {
	if observed == nil {
		var err error
		observed, err = k.readAll(ctx, objects)
		if err != nil {
			return "", err
		}
		if err := k.guardBindings(ctx, nil); err != nil {
			return "", err
		}
	}
	pending, err := k.readiness(objects, observed, waiting)
	if err != nil {
		return "", err
	}
	return pending, k.checkUID(ctx)
}

func (k client) readiness(objects []kubernetes.Object, observed []kubernetes.Fields, waiting *kubernetes.Object) (string, error) {
	revision := k.fluxRevision(k.revision)
	pending := ""
	for i, o := range objects {
		live := observed[i]
		if k.uids[key(o)] != field(live, "metadata", "uid") {
			return "", errConcurrent
		}
		change, err := k.inspect(o, live)
		if err != nil {
			return "", err
		}
		if change != nil {
			return "", fmt.Errorf("binding changed during verification, inspect %s", o.Kind)
		}
		if pending == "" && o.Kind == "CustomResourceDefinition" && !established(live) {
			pending = "waiting for " + o.Metadata.Name
		}
		if o.Kind == "HelmRelease" && pending == "" {
			if field(live, "spec", "values", "image", "digest") != k.config.Applications[intent.OperatorName].OperatorDigest() {
				pending = "waiting for the operator to apply the Application image digest"
			} else if !current(live, o.Kind, intent.OperatorChartDigest) {
				pending = operatorPending
				conditions, _ := child(live, "status")["conditions"].([]any)
				for _, item := range conditions {
					condition, _ := item.(kubernetes.Fields)
					// A strategy update advances generation before Flux clears the old failure.
					if condition["observedGeneration"] == child(live, "metadata")["generation"] &&
						condition["type"] == "Stalled" && condition["status"] == "True" && condition["reason"] == "RetriesExceeded" {
						pending = operatorStalled
					}
				}
			} else if !chartVersionMatches(live, k.config.Applications[intent.OperatorName].Version, intent.OperatorChartDigest) {
				return "", errors.New("operator chart version differs from the declared Application")
			}
		}
		if pending == "" && fluxKind(o.Kind) && !current(live, o.Kind, revision) {
			pending = "waiting for " + o.Kind + " at the published revision"
			if o.Kind == "HelmRepository" {
				pending = "waiting for the trusted Helm repository index"
			}
		}
		if pending != "" && waiting != nil && waiting.Kind == "" {
			*waiting = o
		}
	}
	return pending, nil
}

const operatorStalled = "Flux exhausted retries for the Chomage operator HelmRelease, inspect the release before requesting a retry"
const operatorPending = "waiting for the Chomage Application controller HelmRelease"

// Report only known scheduler conditions, never raw messages or pod specs.
func (k client) operatorWait(ctx context.Context) string {
	pods, err := k.list(ctx, "v1", "Pod", "/api/v1/namespaces/"+intent.OperatorNamespace+"/pods")
	if err != nil {
		return operatorPending
	}
	for _, pod := range pods {
		if field(pod, "spec", "serviceAccountName") != intent.OperatorName {
			continue
		}
		conditions, _ := child(pod, "status")["conditions"].([]any)
		for _, item := range conditions {
			condition, _ := item.(kubernetes.Fields)
			if field(condition, "reason") == "Unschedulable" {
				if strings.Contains(field(condition, "message"), "Insufficient memory") {
					return operatorPending + ", insufficient schedulable memory"
				}
				return operatorPending + ", pod cannot be scheduled"
			}
		}
	}
	return operatorPending
}
