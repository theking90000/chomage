package intent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/configuration/catalog"
)

// Only plain CRDs directly under the root chart's crds/ directory reach
// Kustomize. Its input root exists even for charts without any definitions.
const DefinitionIgnore = "*\n!*/crds/*.yaml\n*.yaml/\n.*\n[Kk]ustomization.yaml\n"

func DefinitionName(app string) string { return "chomage-def-" + app }

// ChartSource is the inline OCIRepository template for the HelmRelease.
func ChartSource(a Application, registry Registry, path string) map[string]any {
	ref := map[string]any{"tag": a.Version}
	if a.Digest != "" {
		ref = map[string]any{"digest": a.Digest}
	}
	spec := map[string]any{"url": "oci://" + path, "ref": ref}
	if registry.Credential != "" {
		spec["secretRef"] = map[string]any{"name": ChartSecret(a.Package.Registry)}
	}
	return map[string]any{
		"kind":     "OCIRepository",
		"metadata": map[string]any{"labels": map[string]any{RegistryLabel: a.Package.Registry}},
		"spec":     spec,
	}
}

// Use the same digest as the Helm release. Resolving the tag a second time
// could pair a new API with an older release. An install attempt can need its
// own CRDs before Helm reports Ready.
func DefinitionDigest(release map[string]any, pin string) string {
	if Digest(pin) {
		return pin
	}
	status := nestedMap(release, "status")
	generation := nestedMap(release, "metadata")["generation"]
	attempt, ok := status["lastAttemptedGeneration"]
	if !ok {
		attempt = status["observedGeneration"]
	}
	digest, _ := status["lastAttemptedRevisionDigest"].(string)
	if !positiveGeneration(generation) || attempt != generation || !Digest(digest) {
		return ""
	}
	return digest
}

func DefinitionSource(path, digest, registry, credential string) map[string]any {
	type fields = map[string]any
	spec := fields{"url": "oci://" + path, "interval": "1m", "timeout": "60s", "provider": "generic", "ref": fields{"digest": digest},
		"layerSelector": fields{"mediaType": "application/vnd.cncf.helm.chart.content.v1.tar+gzip", "operation": "extract"}, "ignore": DefinitionIgnore}
	if credential != "" {
		spec["secretRef"] = fields{"name": ChartSecret(registry)}
	}
	return spec
}

func DefinitionSync(name, uid, instance string) map[string]any {
	type fields = map[string]any
	return fields{"path": "./", "interval": "1m", "wait": true, "force": false, "prune": false, "deletionPolicy": "Orphan", "serviceAccountName": DefinitionInstaller,
		"sourceRef":      fields{"kind": "OCIRepository", "name": DefinitionName(name)},
		"commonMetadata": fields{"labels": fields{"chomage.dev/owner": catalog.Owner, "chomage.dev/instance": instance, ApplicationLabel: name, ApplicationUIDLabel: uid}}}
}

type Get func(ctx context.Context, api, kind, namespace, name string) (map[string]any, error)
type List func(ctx context.Context, api, kind, namespace string) ([]map[string]any, error)

// Discover uses Flux's current inventory, never all CRDs left in the cluster.
// A failed read leaves unrelated providers available to the editor. A grant
// planner needs a complete inventory before interpreting absence as withdrawal.
func Discover(ctx context.Context, get Get, list List) (*catalog.Catalog, error) {
	approved, err := get(ctx, "v1", "ConfigMap", DefaultWorkloads, RegistryApprovals)
	if err != nil {
		return nil, err
	}
	labels := nestedMap(approved, "metadata", "labels")
	instance, _ := labels["chomage.dev/instance"].(string)
	if labels["chomage.dev/owner"] != "bootstrap" || !UUID(instance) || nestedMap(approved, "metadata")["deletionTimestamp"] != nil {
		return nil, errors.New("unverified Registry approvals")
	}
	data := map[string]string{}
	for key, v := range nestedMap(approved, "data") {
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("invalid Registry approval")
		}
		data[key] = s
	}
	apps, err := list(ctx, APIVersion("Application"), "Application", DefaultWorkloads)
	if err != nil {
		return nil, err
	}
	owners := map[string][]string{}
	var pending error
	for _, app := range apps {
		m := nestedMap(app, "metadata")
		name, _ := m["name"].(string)
		if name == PlatformName || m["deletionTimestamp"] != nil {
			continue
		}
		if !Name(name) {
			return nil, errors.New("invalid Application identity")
		}
		defs, err := providerDefinitions(ctx, get, app, name, instance, data)
		if err != nil {
			if pending == nil {
				pending = fmt.Errorf("Application/%s, %w", name, err)
			}
			continue
		}
		if len(defs) > 0 {
			owners[name] = defs
		}
	}
	selected, err := DistributionCatalog().Extend(owners)
	if err != nil {
		return nil, err
	}
	return selected, pending
}

func providerDefinitions(ctx context.Context, get Get, app map[string]any, name, instance string, data map[string]string) ([]string, error) {
	uid, _ := nestedMap(app, "metadata")["uid"].(string)
	pkg := nestedMap(app, "spec", "package")
	registry, _ := pkg["registry"].(string)
	chart, _ := pkg["name"].(string)
	a := Package{Registry: registry, Name: chart}
	version, _ := nestedMap(app, "spec")["version"].(string)
	pin, _ := nestedMap(app, "spec")["digest"].(string)
	if !UUID(uid) || !syncedBy(app, PlatformName, DefaultSync) || !ValidApplication(name, a, version) || pin != "" && !Digest(pin) {
		return nil, errors.New("invalid API provider")
	}
	if _, ok := data[registry]; !ok {
		return nil, nil
	}
	read := func(api, kind, id string) (map[string]any, error) {
		obj, err := get(ctx, api, kind, DefaultWorkloads, id)
		if err != nil {
			return nil, err
		}
		if obj == nil || nestedMap(obj, "metadata")["deletionTimestamp"] != nil {
			return nil, fmt.Errorf("waiting for %s/%s", kind, id)
		}
		return obj, nil
	}
	r, err := read(APIVersion("Registry"), "Registry", registry)
	if err != nil {
		return nil, err
	}
	repo, _ := nestedMap(r, "spec")["repository"].(string)
	credential, _ := nestedMap(r, "spec")["credential"].(string)
	reg := Registry{Repository: repo, Credential: credential}
	path, ok := reg.Path(a)
	if !ok || !syncedBy(r, PlatformName, DefaultSync) || !ApprovedRegistry(data, registry, reg) || nestedMap(r, "spec")["credential"] != nil && credential == "" {
		return nil, nil
	}
	child := func(api, kind, id string) (map[string]any, error) {
		o, err := read(api, kind, id)
		if err != nil {
			return nil, err
		}
		refs, _ := nestedMap(o, "metadata")["ownerReferences"].([]any)
		if len(refs) == 1 {
			ref, _ := refs[0].(map[string]any)
			if ref["name"] == name && ref["uid"] == uid && ref["controller"] == true && ref["kind"] == "Application" && ref["apiVersion"] == APIVersion("Application") {
				return o, nil
			}
		}
		return nil, fmt.Errorf("unverified %s/%s", kind, id)
	}
	hr, err := child("helm.toolkit.fluxcd.io/v2", "HelmRelease", name)
	if err != nil {
		return nil, err
	}
	release := nestedMap(hr, "spec")
	expected := ChartSource(Application{Package: a, Version: version, Digest: pin}, reg, path)
	digest := DefinitionDigest(hr, pin)
	if digest == "" || !reflect.DeepEqual(release["chart"], expected) || release["chartRef"] != nil || release["suspend"] == true {
		return nil, errors.New("waiting for selected chart")
	}
	id := DefinitionName(name)
	src, err := child("source.toolkit.fluxcd.io/v1", "OCIRepository", id)
	if err != nil {
		return nil, err
	}
	ks, err := child("kustomize.toolkit.fluxcd.io/v1", "Kustomization", id)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(src["spec"], DefinitionSource(path, digest, registry, credential)) ||
		!reflect.DeepEqual(ks["spec"], DefinitionSync(name, uid, instance)) || !DefinitionsReady(src, ks, digest) {
		return nil, errors.New("waiting for Flux to reconcile resource definitions")
	}
	return installedDefinitions(ctx, get, ks, id, instance, name, uid)
}

func installedDefinitions(ctx context.Context, get Get, ks map[string]any, id, instance, name, uid string) ([]string, error) {
	entries, ok := nestedMap(ks, "status", "inventory")["entries"].([]any)
	if !ok {
		return nil, errors.New("missing Flux inventory")
	}
	var definitions []string
	for _, raw := range entries {
		entry, _ := raw.(map[string]any)
		identifier, _ := entry["id"].(string)
		parts := strings.Split(identifier, "_")
		if len(parts) != 4 || parts[0] != "" || parts[2] != "apiextensions.k8s.io" || parts[3] != "CustomResourceDefinition" || entry["v"] != "v1" || len(validation.IsDNS1123Subdomain(parts[1])) != 0 {
			return nil, errors.New("invalid definition inventory")
		}
		crd := parts[1]
		const api = "apiextensions.k8s.io/v1"
		const kind = "CustomResourceDefinition"
		live, err := get(ctx, api, kind, "", crd)
		if err != nil {
			return nil, err
		}
		labels := nestedMap(live, "metadata", "labels")
		established := map[string]bool{}
		conditions, _ := nestedMap(live, "status")["conditions"].([]any)
		for _, item := range conditions {
			cond, _ := item.(map[string]any)
			typ, _ := cond["type"].(string)
			established[typ] = cond["status"] == "True"
		}
		if !syncedBy(live, id, DefaultWorkloads) || labels["chomage.dev/owner"] != catalog.Owner ||
			labels["chomage.dev/instance"] != instance || labels[ApplicationLabel] != name || labels[ApplicationUIDLabel] != uid ||
			nestedMap(live, "metadata")["deletionTimestamp"] != nil || !established["Established"] || !established["NamesAccepted"] {
			return nil, fmt.Errorf("waiting for verified definition %s", crd)
		}
		data, err := json.Marshal(map[string]any{"apiVersion": api, "kind": kind, "metadata": map[string]string{"name": crd}, "spec": live["spec"]})
		if err != nil {
			return nil, err
		}
		definitions = append(definitions, string(data))
	}
	return definitions, nil
}

func DefinitionsReady(src, ks map[string]any, digest string) bool {
	if !Digest(digest) || nestedMap(src, "status", "artifact")["revision"] != digest || nestedMap(ks, "status")["lastAppliedRevision"] != digest {
		return false
	}
	for _, obj := range []map[string]any{src, ks} {
		generation := nestedMap(obj, "metadata")["generation"]
		if !positiveGeneration(generation) || nestedMap(obj, "status")["observedGeneration"] != generation {
			return false
		}
		conditions, _ := nestedMap(obj, "status")["conditions"].([]any)
		ready := false
		for _, item := range conditions {
			cond, _ := item.(map[string]any)
			switch cond["type"] {
			case "Ready":
				if ready || cond["status"] != "True" || cond["observedGeneration"] != generation {
					return false
				}
				ready = true
			case "Reconciling", "Stalled":
				if cond["status"] != "False" {
					return false
				}
			}
		}
		if !ready {
			return false
		}
	}
	return true
}

func positiveGeneration(generation any) bool {
	switch g := generation.(type) {
	case int64:
		return g > 0
	case float64:
		return g > 0 && float64(int64(g)) == g
	}
	return false
}

func syncedBy(obj map[string]any, name, namespace string) bool {
	labels := nestedMap(obj, "metadata", "labels")
	return labels["kustomize.toolkit.fluxcd.io/name"] == name && labels["kustomize.toolkit.fluxcd.io/namespace"] == namespace
}

func nestedMap(obj map[string]any, path ...string) map[string]any {
	for _, key := range path {
		obj, _ = obj[key].(map[string]any)
	}
	return obj
}
