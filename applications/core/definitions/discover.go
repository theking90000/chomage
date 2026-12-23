// Package definitions derives Flux resources for Application APIs and verifies the installed definitions.
package definitions

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/catalog"
)

// Owner marks CRDs reconciled by Flux for an Application.
const Owner = "extensions"

// Only plain CRDs directly under the root chart's crds/ directory reach
// Kustomize. Its input root exists even for charts without any definitions.
const Ignore = "*\n!*/crds/*.yaml\n*.yaml/\n.*\n[Kk]ustomization.yaml\n"

func Name(app string) string { return "chomage-def-" + app }

// ChartSource is the inline OCIRepository template for the HelmRelease.
func ChartSource(a coreapi.Application, registry coreapi.Registry, path string) map[string]any {
	ref := map[string]any{"tag": a.Version}
	if a.Digest != "" {
		ref = map[string]any{"digest": a.Digest}
	}
	spec := map[string]any{"url": "oci://" + path, "ref": ref}
	if registry.Credential != "" {
		spec["secretRef"] = map[string]any{"name": coreapi.ChartSecret(a.Package.Registry)}
	}
	labels := map[string]any{coreapi.RegistryLabel: a.Package.Registry}
	if id := registry.Publisher(a.Package); id != "" {
		labels[coreapi.PublisherLabel] = id
	}
	return map[string]any{
		"kind":     "OCIRepository",
		"metadata": map[string]any{"labels": labels},
		"spec":     spec,
	}
}

// Use the same digest as the Helm release. Resolving the tag a second time
// could pair a new API with an older release. An install attempt can need its
// own CRDs before Helm reports Ready.
func Digest(release map[string]any, pin string) string {
	if coreapi.Digest(pin) {
		return pin
	}
	status := nestedMap(release, "status")
	generation := nestedMap(release, "metadata")["generation"]
	attempt, ok := status["lastAttemptedGeneration"]
	if !ok {
		attempt = status["observedGeneration"]
	}
	digest, _ := status["lastAttemptedRevisionDigest"].(string)
	if !positiveGeneration(generation) || attempt != generation || !coreapi.Digest(digest) {
		return ""
	}
	return digest
}

func Source(path, digest, registry, credential string) map[string]any {
	type fields = map[string]any
	spec := fields{"url": "oci://" + path, "interval": "1m", "timeout": "60s", "provider": "generic", "ref": fields{"digest": digest},
		"layerSelector": fields{"mediaType": "application/vnd.cncf.helm.chart.content.v1.tar+gzip", "operation": "extract"}, "ignore": Ignore}
	if credential != "" {
		spec["secretRef"] = fields{"name": coreapi.ChartSecret(registry)}
	}
	return spec
}

func Sync(name, uid, instance, publisher string) map[string]any {
	type fields = map[string]any
	labels := fields{"chomage.dev/owner": Owner, "chomage.dev/instance": instance, coreapi.ApplicationLabel: name, coreapi.ApplicationUIDLabel: uid}
	if publisher != "" {
		labels[coreapi.PublisherLabel] = publisher
	}
	return fields{"path": "./", "interval": "1m", "wait": true, "force": false, "prune": false, "deletionPolicy": "Orphan", "serviceAccountName": cmp.Or(publisher, coreapi.DefinitionInstaller),
		"sourceRef":      fields{"kind": "OCIRepository", "name": cmp.Or(publisher, Name(name))},
		"commonMetadata": fields{"labels": labels}}
}

type Get func(ctx context.Context, api, kind, namespace, name string) (map[string]any, error)
type List func(ctx context.Context, api, kind, namespace string) ([]map[string]any, error)

// Discover uses Flux's current inventory, never all CRDs left in the cluster.
// A failed read leaves unrelated providers available to the editor. A grant
// planner needs a complete inventory before interpreting absence as withdrawal.
func Discover(ctx context.Context, base *catalog.Catalog, get Get, list List) (*catalog.Catalog, error) {
	approved, err := get(ctx, "v1", "ConfigMap", coreapi.DefaultWorkloads, coreapi.RegistryApprovals)
	if err != nil {
		return nil, err
	}
	labels := nestedMap(approved, "metadata", "labels")
	instance, _ := labels["chomage.dev/instance"].(string)
	if labels["chomage.dev/owner"] != "bootstrap" || !coreapi.UUID(instance) || nestedMap(approved, "metadata")["deletionTimestamp"] != nil {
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
	apps, err := list(ctx, base.Lookup(catalog.GroupKind{Group: coreapi.Group, Kind: "Application"}).APIVersion(), "Application", coreapi.DefaultWorkloads)
	if err != nil {
		return nil, err
	}
	owners := map[string][]string{}
	var pending error
	for _, app := range apps {
		m := nestedMap(app, "metadata")
		name, _ := m["name"].(string)
		if name == coreapi.PlatformName || m["deletionTimestamp"] != nil {
			continue
		}
		if !coreapi.Name(name) {
			return nil, errors.New("invalid Application identity")
		}
		defs, err := providerDefinitions(ctx, base, get, app, name, instance, data)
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
	selected, err := base.Extend(owners)
	if err != nil {
		return nil, err
	}
	return selected, pending
}

func providerDefinitions(ctx context.Context, base *catalog.Catalog, get Get, app map[string]any, name, instance string, data map[string]string) ([]string, error) {
	uid, _ := nestedMap(app, "metadata")["uid"].(string)
	pkg := nestedMap(app, "spec", "package")
	registry, _ := pkg["registry"].(string)
	chart, _ := pkg["name"].(string)
	a := coreapi.Package{Registry: registry, Name: chart}
	version, _ := nestedMap(app, "spec")["version"].(string)
	pin, _ := nestedMap(app, "spec")["digest"].(string)
	if !coreapi.UUID(uid) || !syncedBy(app, coreapi.PlatformName, coreapi.DefaultSync) || !coreapi.ValidApplication(name, a, version) || pin != "" && !coreapi.Digest(pin) {
		return nil, errors.New("invalid API provider")
	}
	if _, ok := data[registry]; !ok {
		return nil, nil
	}
	read := func(api, kind, id string) (map[string]any, error) {
		obj, err := get(ctx, api, kind, coreapi.DefaultWorkloads, id)
		if err != nil {
			return nil, err
		}
		if obj == nil || nestedMap(obj, "metadata")["deletionTimestamp"] != nil {
			return nil, fmt.Errorf("waiting for %s/%s", kind, id)
		}
		return obj, nil
	}
	r, err := read(base.Lookup(catalog.GroupKind{Group: coreapi.Group, Kind: "Registry"}).APIVersion(), "Registry", registry)
	if err != nil {
		return nil, err
	}
	reg, valid := coreapi.RegistryFromSpec(nestedMap(r, "spec"))
	path, ok := reg.Path(a)
	if !valid || !ok || !syncedBy(r, coreapi.PlatformName, coreapi.DefaultSync) || !coreapi.ApprovedPackage(data, a, reg) {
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
			if ref["name"] == name && ref["uid"] == uid && ref["controller"] == true && ref["kind"] == "Application" && ref["apiVersion"] == base.Lookup(catalog.GroupKind{Group: coreapi.Group, Kind: "Application"}).APIVersion() {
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
	expected := ChartSource(coreapi.Application{Package: a, Version: version, Digest: pin}, reg, path)
	if pin == "" && !reflect.DeepEqual(release["chart"], expected) {
		meta, err := child("source.toolkit.fluxcd.io/v1", "OCIRepository", PackageName(name))
		if err != nil {
			return nil, err
		}
		ns, _ := nestedMap(app, "spec")["namespace"].(string)
		resolved, _, reason := ResolvePackage(meta, name, uid, instance, coreapi.Application{Package: a, Version: version, Namespace: ns}, reg)
		if reason != "" {
			return nil, errors.New("waiting for selected package")
		}
		pin = resolved.Digest
		expected = ChartSource(resolved, reg, path)
	}
	digest := Digest(hr, pin)
	if digest == "" || !reflect.DeepEqual(release["chart"], expected) || release["chartRef"] != nil || release["suspend"] == true {
		return nil, errors.New("waiting for selected chart")
	}
	id := Name(name)
	publisher := reg.Publisher(a)
	src, err := child("source.toolkit.fluxcd.io/v1", "OCIRepository", cmp.Or(publisher, id))
	if err != nil {
		return nil, err
	}
	ks, err := child("kustomize.toolkit.fluxcd.io/v1", "Kustomization", id)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(src["spec"], Source(path, digest, registry, reg.Credential)) ||
		!reflect.DeepEqual(ks["spec"], Sync(name, uid, instance, publisher)) || !Ready(src, ks, digest) {
		return nil, errors.New("waiting for Flux to reconcile resource definitions")
	}
	return installedDefinitions(ctx, get, ks, instance, name, uid, publisher, data)
}

func installedDefinitions(ctx context.Context, get Get, ks map[string]any, instance, name, uid, publisher string, approvals map[string]string) ([]string, error) {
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
		group, _ := nestedMap(live, "spec")["group"].(string)
		if catalog.DelegatableGroup(group) != (publisher != "") ||
			publisher != "" && (approvals[coreapi.GroupApprovalPrefix+group] != publisher || labels[coreapi.PublisherLabel] != publisher) {
			return nil, errors.New("definition outside the approved publisher's API groups")
		}
		if !syncedBy(live, Name(name), coreapi.DefaultWorkloads) || labels["chomage.dev/owner"] != Owner ||
			labels["chomage.dev/instance"] != instance || labels[coreapi.ApplicationLabel] != name || labels[coreapi.ApplicationUIDLabel] != uid ||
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

func Ready(src, ks map[string]any, digest string) bool {
	if !coreapi.Digest(digest) || nestedMap(src, "status", "artifact")["revision"] != digest || nestedMap(ks, "status")["lastAppliedRevision"] != digest {
		return false
	}
	return current(src, ks)
}

func current(objects ...map[string]any) bool {
	for _, obj := range objects {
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
