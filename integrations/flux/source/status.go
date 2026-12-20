package source

import "github.com/theking90000/chomage/configuration/intent"

// Application returns an invalid declaration for malformed optional fields
// so they cannot silently select a different release.
func Application(live map[string]any) intent.Application {
	spec, _ := live["spec"].(map[string]any)
	var app intent.Application
	pkg, _ := spec["package"].(map[string]any)
	if len(pkg) != 2 {
		return intent.Application{}
	}
	app.Package.Registry, _ = pkg["registry"].(string)
	app.Package.Name, _ = pkg["name"].(string)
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

// ReconciliationEnabled accepts the Flux default and explicit false.
// An invalid suspend value cannot establish that the object will reconcile.
func ReconciliationEnabled(spec map[string]any) bool {
	suspended, present := spec["suspend"]
	return !present || suspended == false
}

// PlatformChartRef requires the component's own OCIRepository. Flux resolves
// an omitted chartRef namespace in the HelmRelease's namespace.
func PlatformChartRef(spec map[string]any, name, namespace string) bool {
	ref, _ := spec["chartRef"].(map[string]any)
	ns, present := ref["namespace"]
	return ref["kind"] == "OCIRepository" && ref["name"] == name && (!present || ns == namespace)
}

// SyncedBy checks Flux ownership independently of a resource's file path.
func SyncedBy(live map[string]any, name, namespace string) bool {
	meta, _ := live["metadata"].(map[string]any)
	labels, _ := meta["labels"].(map[string]any)
	return labels["kustomize.toolkit.fluxcd.io/name"] == name && labels["kustomize.toolkit.fluxcd.io/namespace"] == namespace
}

type HealthState uint8

const (
	Unknown HealthState = iota
	Progressing
	Ready
	Failed
)

// Health reads Flux conditions from CLI JSON or an unstructured informer.
// A current failure can precede status.observedGeneration. Success requires
// both observations and no active Stalled or Reconciling condition.
func Health(live map[string]any) HealthState {
	meta, _ := live["metadata"].(map[string]any)
	status, _ := live["status"].(map[string]any)
	generation := meta["generation"]
	switch g := generation.(type) {
	case int64:
		if g < 1 {
			return Unknown
		}
	case float64:
		if g < 1 || float64(int64(g)) != g {
			return Unknown
		}
	default:
		return Unknown
	}
	conditions, _ := status["conditions"].([]any)
	byType := make(map[string]map[string]any, len(conditions))
	for _, item := range conditions {
		condition, _ := item.(map[string]any)
		typ, _ := condition["type"].(string)
		if typ == "" || byType[typ] != nil {
			return Unknown
		}
		byType[typ] = condition
	}
	if stalled := byType["Stalled"]; stalled != nil && stalled["status"] != "False" {
		if stalled["status"] == "True" && stalled["observedGeneration"] == generation {
			return Failed
		}
		return Unknown
	}
	if active := byType["Reconciling"]; active != nil && active["status"] != "False" {
		if active["status"] == "True" && active["observedGeneration"] == generation {
			return Progressing
		}
		return Unknown
	}
	ready := byType["Ready"]
	if ready["observedGeneration"] != generation {
		return Unknown
	}
	if ready["status"] == "False" {
		return Failed
	}
	if ready["status"] == "True" && status["observedGeneration"] == generation {
		return Ready
	}
	return Unknown
}
