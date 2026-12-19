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
	revision := k.fluxRevision(oid)
	pending := ""
	for _, o := range k.desired() {
		live, err := k.stable(ctx, o)
		if err != nil {
			return "", err
		}
		change, err := inspect(o, live)
		if err != nil {
			return "", err
		}
		if change != nil {
			return "", fmt.Errorf("binding changed during verification, inspect %s", o.Kind)
		}
		if o.Kind == "CustomResourceDefinition" && !established(live) {
			pending = "waiting for " + o.Metadata.Name
		}
		if o.Kind == "HelmRelease" && pending == "" {
			if !current(live, o.Kind, intent.OperatorChartDigest) {
				pending = "waiting for the Chomage Application controller HelmRelease"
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
	}
	if err := k.guardBindings(ctx, nil); err != nil {
		return "", err
	}
	if err := k.checkUID(ctx); err != nil {
		return "", err
	}
	return pending, nil
}
