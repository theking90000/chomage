package definitions

import (
	"reflect"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
)

func PackageName(app string) string { return "chomage-meta-" + app }

// Resolve the manifest before choosing an installer. A tag can move, so all
// downstream consumers use the digest returned with these annotations.
func PackageSource(a coreapi.Application, r coreapi.Registry, path string) map[string]any {
	spec := Source(path, a.Digest, a.Package.Registry, r.Credential)
	delete(spec, "ignore")
	spec["layerSelector"].(map[string]any)["operation"] = "copy"
	if a.Digest == "" {
		spec["ref"] = map[string]any{"tag": a.Version}
	}
	return spec
}

func ResolvePackage(obj map[string]any, name, uid, instance string, a coreapi.Application, r coreapi.Registry) (coreapi.Application, string, string) {
	meta := nestedMap(obj, "metadata")
	labels := nestedMap(meta, "labels")
	refs, _ := meta["ownerReferences"].([]any)
	if !coreapi.UUID(uid) || !coreapi.UUID(instance) || len(refs) != 1 || meta["deletionTimestamp"] != nil {
		return a, "", "PackageOwnershipConflict"
	}
	ref, _ := refs[0].(map[string]any)
	if ref["name"] != name || ref["uid"] != uid || ref["controller"] != true || ref["kind"] != "Application" || ref["apiVersion"] != "chomage.dev/v1" ||
		labels["chomage.dev/instance"] != instance || labels[coreapi.RegistryLabel] != a.Package.Registry || labels[coreapi.ApplicationLabel] != name || labels[coreapi.ApplicationUIDLabel] != uid {
		return a, "", "PackageOwnershipConflict"
	}
	path, ok := r.Path(a.Package)
	if !ok || !reflect.DeepEqual(obj["spec"], PackageSource(a, r, path)) || !current(obj) {
		return a, "", "WaitingForPackage"
	}
	artifact := nestedMap(obj, "status", "artifact")
	revision, _ := artifact["revision"].(string)
	if a.Digest == "" {
		var found bool
		revision, found = strings.CutPrefix(revision, a.Version+"@")
		if !found {
			return a, "", "WaitingForPackage"
		}
	} else if a.Digest != revision {
		return a, "", "WaitingForPackage"
	}
	if !coreapi.Digest(revision) {
		return a, "", "WaitingForPackage"
	}
	annotations := nestedMap(artifact, "metadata")
	if artifact["metadata"] != nil && annotations == nil {
		return a, "", "InvalidPackageRequirements"
	}
	isolated := annotations["chomage.dev/isolated"]
	if isolated != nil && isolated != "true" && isolated != "false" {
		return a, "", "InvalidPackageRequirements"
	}
	required := isolated == "true" || annotations["chomage.dev/upstream-crds"] != nil || annotations["chomage.dev/credential-image"] != nil
	var reads string
	if value, ok := annotations[coreapi.RuntimeAnnotation]; ok {
		raw, _ := value.(string)
		rules, err := coreapi.RuntimeReads(raw, nil)
		if err != nil {
			return a, "", "InvalidPackageRequirements"
		}
		if len(rules) > 0 {
			required = true
			if r.AllowsReads(rules) {
				reads = raw
			} else if len(r.RuntimeRules) > 0 || a.Digest == "" || a.Namespace != coreapi.IsolatedNamespace {
				return a, "", "RuntimeAccessDenied"
			}
		}
	}
	if required {
		if a.Namespace != "" && a.Namespace != coreapi.IsolatedNamespace {
			return a, "", "IsolationRequired"
		}
		a.Namespace = coreapi.IsolatedNamespace
	}
	a.Digest = revision
	return a, reads, ""
}
