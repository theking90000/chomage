package source

import "github.com/theking90000/chomage/configuration/intent"

// Application returns an invalid declaration for malformed optional fields
// so they cannot silently select a different release.
func Application(live map[string]any) intent.Application {
	spec, _ := live["spec"].(map[string]any)
	var app intent.Application
	app.Package, _ = spec["package"].(string)
	app.Version, _ = spec["version"].(string)
	app.Digest, _ = spec["digest"].(string)
	app.Values, _ = spec["values"].(map[string]any)
	if _, present := spec["digest"]; present && app.Digest == "" {
		return intent.Application{}
	}
	if _, present := spec["values"]; present && app.Values == nil {
		return intent.Application{}
	}
	return app
}

// Delegation reads the defaults shared with the Git loader. An ill-typed
// declaration cannot enable a grant or masquerade as an explicit revocation.
func Delegation(cluster map[string]any) (syncNS string, enabled, valid bool) {
	spec, _ := cluster["spec"].(map[string]any)
	if spec == nil {
		return "", false, false
	}
	syncNS = intent.DefaultSync
	if value, found := spec["syncNamespace"]; found {
		syncNS, _ = value.(string)
		if !intent.Name(syncNS) {
			return "", false, false
		}
	}
	if raw, found := spec["operator"]; found {
		operator, ok := raw.(map[string]any)
		if !ok {
			return "", false, false
		}
		if value, found := operator["selfUpdate"]; found {
			enabled, ok = value.(bool)
			if !ok {
				return "", false, false
			}
		}
	}
	return syncNS, enabled, true
}

// SyncedBy checks Flux ownership independently of a resource's file path.
func SyncedBy(live map[string]any, name, namespace string) bool {
	meta, _ := live["metadata"].(map[string]any)
	labels, _ := meta["labels"].(map[string]any)
	return labels["kustomize.toolkit.fluxcd.io/name"] == name && labels["kustomize.toolkit.fluxcd.io/namespace"] == namespace
}

// CurrentGeneration accepts both the CLI's JSON numbers and the controller's
// unstructured integers. The generation and both observations must agree.
func CurrentGeneration(live map[string]any) bool {
	meta, _ := live["metadata"].(map[string]any)
	status, _ := live["status"].(map[string]any)
	generation := meta["generation"]
	switch g := generation.(type) {
	case int64:
		if g < 1 {
			return false
		}
	case float64:
		if g < 1 || float64(int64(g)) != g {
			return false
		}
	default:
		return false
	}
	if status["observedGeneration"] != generation {
		return false
	}
	conditions, _ := status["conditions"].([]any)
	seen := map[string]bool{}
	for _, item := range conditions {
		condition, _ := item.(map[string]any)
		typ, _ := condition["type"].(string)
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
	return seen["Ready"]
}
