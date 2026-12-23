package definitions

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/distribution"
)

func TestDiscoverProvider(t *testing.T) {
	const (
		instance = "9d1c26df-b04f-4e16-adf5-5bcfaf045d1f"
		uid      = "59e927e5-2450-46c9-8682-07af5d6e0fd8"
		crd      = "httpmessages.http.example.org"
		repo     = "example.org/community"
	)
	raw, err := os.ReadFile("../../http/chart/crds/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + strings.Repeat("a", 64)
	id := Name("web")
	type object = map[string]any
	type fixture = map[string]object
	for _, tc := range []struct {
		name              string
		change            func(fixture)
		ready, incomplete bool
	}{
		{"ready", func(fixture) {}, true, false},
		{"unapproved", func(m fixture) { delete(nestedMap(m["ConfigMap"], "data"), "community") }, false, false},
		{"changed source", func(m fixture) { nestedMap(m["Registry"], "spec")["repository"] = "example.org/other" }, false, false},
		{"pending sibling", func(m fixture) {
			m["other"] = object{"metadata": object{"name": "other", "uid": instance, "labels": nestedMap(m["Application"], "metadata", "labels")}, "spec": m["Application"]["spec"]}
		}, true, true},
		{"empty chart", func(m fixture) { nestedMap(m["Kustomization"], "status", "inventory")["entries"] = []any{} }, false, false},
		{"missing inventory", func(m fixture) { delete(nestedMap(m["Kustomization"], "status"), "inventory") }, false, true},
		{"foreign entry", func(m fixture) {
			nestedMap(m["Kustomization"], "status", "inventory")["entries"] = []any{object{"id": "_secrets__Secret", "v": "v1"}}
		}, false, true},
		{"foreign CRD", func(m fixture) {
			nestedMap(m["CustomResourceDefinition"], "metadata", "labels")[coreapi.ApplicationUIDLabel] = "other"
		}, false, true},
		{"bootstrap dependency in public inventory", func(m fixture) {
			nestedMap(m["CustomResourceDefinition"], "metadata", "labels")["chomage.dev/owner"] = "bootstrap"
		}, false, true},
		{"other sync", func(m fixture) {
			nestedMap(m["CustomResourceDefinition"], "metadata", "labels")["kustomize.toolkit.fluxcd.io/name"] = "other"
		}, false, true},
		{"recreated provider", func(m fixture) { nestedMap(m["Application"], "metadata")["uid"] = instance }, false, true},
		{"new sync generation", func(m fixture) { nestedMap(m["Kustomization"], "metadata")["generation"] = int64(2) }, false, true},
		{"new release generation", func(m fixture) { nestedMap(m["HelmRelease"], "metadata")["generation"] = int64(2) }, false, true},
		{"changed pin", func(m fixture) { nestedMap(m["Application"], "spec")["digest"] = "sha256:" + strings.Repeat("b", 64) }, false, true},
		{"stale digest", func(m fixture) {
			nestedMap(m["Kustomization"], "status")["lastAppliedRevision"] = "sha256:" + strings.Repeat("b", 64)
		}, false, true},
		{"other URL", func(m fixture) { nestedMap(m["OCIRepository"], "spec")["url"] = "oci://example.org/foreign" }, false, true},
		{"suspended", func(m fixture) { nestedMap(m["Kustomization"], "spec")["suspend"] = true }, false, true},
		{"unavailable", func(m fixture) { delete(m, "CustomResourceDefinition") }, false, true},
		{"not established", func(m fixture) { delete(m["CustomResourceDefinition"], "status") }, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var live object
			if err := yaml.Unmarshal(raw, &live); err != nil {
				t.Fatal(err)
			}
			synced := object{"kustomize.toolkit.fluxcd.io/name": coreapi.PlatformName, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultSync}
			nestedMap(live, "metadata")["labels"] = object{"chomage.dev/owner": Owner, "chomage.dev/instance": instance, coreapi.ApplicationLabel: "web", coreapi.ApplicationUIDLabel: uid, "kustomize.toolkit.fluxcd.io/name": id, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultWorkloads}
			live["status"] = object{"conditions": []any{object{"type": "NamesAccepted", "status": "True"}, object{"type": "Established", "status": "True"}}}
			child := func(spec, status object) object {
				status["observedGeneration"] = int64(1)
				status["conditions"] = []any{object{"type": "Ready", "status": "True", "observedGeneration": int64(1)}}
				owner := object{"apiVersion": distribution.APIVersion("Application"), "kind": "Application", "controller": true, "uid": uid, "name": "web"}
				return object{"metadata": object{"generation": int64(1), "ownerReferences": []any{owner}}, "spec": spec, "status": status}
			}
			objects := fixture{
				"ConfigMap":                {"metadata": object{"labels": object{"chomage.dev/owner": "bootstrap", "chomage.dev/instance": instance}}, "data": object{"community": repo, "community.credential": ""}},
				"Registry":                 {"metadata": object{"labels": synced}, "spec": object{"repository": repo}},
				"Application":              {"metadata": object{"name": "web", "uid": uid, "labels": synced}, "spec": object{"package": object{"name": "charts/http", "registry": "community"}, "version": "1.0.0"}},
				"HelmRelease":              child(object{"chart": object{"kind": "OCIRepository", "metadata": object{"labels": object{coreapi.RegistryLabel: "community"}}, "spec": object{"url": "oci://" + repo + "/charts/http", "ref": object{"tag": "1.0.0"}}}}, object{"lastAttemptedRevisionDigest": digest, "lastAttemptedGeneration": int64(1)}),
				"OCIRepository":            child(Source(repo+"/charts/http", digest, "community", ""), object{"artifact": object{"revision": digest}}),
				"Kustomization":            child(Sync("web", uid, instance, ""), object{"lastAppliedRevision": digest, "inventory": object{"entries": []any{object{"id": "_" + crd + "_apiextensions.k8s.io_CustomResourceDefinition", "v": "v1"}}}}),
				"CustomResourceDefinition": live,
			}
			tc.change(objects)
			get := func(_ context.Context, api, kind, namespace, name string) (object, error) {
				if kind == "HelmRelease" && name == "other" {
					return nil, nil
				}
				wanted := map[string]string{"ConfigMap": coreapi.RegistryApprovals, "Registry": "community", "HelmRelease": "web", "OCIRepository": id, "Kustomization": id, "CustomResourceDefinition": crd}
				if wanted[kind] != name || (kind == "CustomResourceDefinition") != (namespace == "") {
					t.Fatal("unexpected object", api, kind, namespace, name)
				}
				if o := objects[kind]; o != nil {
					return o, nil
				}
				return nil, errors.New("unavailable")
			}
			list := func(_ context.Context, api, kind, namespace string) ([]object, error) {
				if api != distribution.APIVersion("Application") || kind != "Application" || namespace != coreapi.DefaultWorkloads {
					t.Fatal("unexpected list", api, kind, namespace)
				}
				apps := []object{objects["Application"]}
				if other := objects["other"]; other != nil {
					apps = append(apps, other)
				}
				return apps, nil
			}
			selected, err := Discover(t.Context(), distribution.Catalog(), get, list)
			ready := selected != nil && selected.Lookup(catalog.GroupKind{Group: "http.example.org", Kind: "HTTPMessage"}).Resource == "httpmessages"
			if ready != tc.ready || (err != nil) != tc.incomplete {
				t.Fatalf("ready = %v, error = %v", ready, err)
			}
		})
	}
}
