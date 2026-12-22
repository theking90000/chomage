package intent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/catalog"
	"go.yaml.in/yaml/v3"
)

func TestDiscoverProvider(t *testing.T) {
	const (
		instance = "9d1c26df-b04f-4e16-adf5-5bcfaf045d1f"
		uid      = "59e927e5-2450-46c9-8682-07af5d6e0fd8"
		crd      = "httpmessages.http.example.org"
	)
	raw, err := os.ReadFile("../../applications/http/chart/crds/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + strings.Repeat("a", 64)
	obs, err := json.Marshal(catalog.Observation{Path: "example.org/charts/http", UID: uid, Generation: 1, Digest: digest, Reason: "Ready", Definitions: []string{crd}})
	if err != nil {
		t.Fatal(err)
	}
	type object = map[string]any
	config := func(data object) object {
		return object{"metadata": object{"labels": object{"chomage.dev/owner": "bootstrap", "chomage.dev/instance": instance}}, "data": data}
	}
	for _, tc := range []struct {
		name              string
		change            func(map[string]object)
		ready, incomplete bool
	}{
		{"ready", func(map[string]object) {}, true, false},
		{"unapproved", func(m map[string]object) { delete(nestedMap(m[catalog.Approvals], "data"), "web") }, false, false},
		{"changed source", func(m map[string]object) { nestedMap(m[catalog.Approvals], "data")["web"] = "example.org/other/chart" }, false, true},
		{"pending sibling", func(m map[string]object) {
			nestedMap(m[catalog.Approvals], "data")["other"] = "example.org/charts/http"
		}, true, true},
		{"pending", func(m map[string]object) { delete(m[catalog.Observations], "data") }, false, true},
		{"foreign observation", func(m map[string]object) {
			nestedMap(m[catalog.Observations], "metadata", "labels")["chomage.dev/instance"] = "other"
		}, false, true},
		{"foreign CRD", func(m map[string]object) { nestedMap(m[crd], "metadata", "labels")[ApplicationUIDLabel] = "other" }, false, true},
		{"recreated provider", func(m map[string]object) { nestedMap(m["web"], "metadata")["uid"] = instance }, false, true},
		{"new generation", func(m map[string]object) { nestedMap(m["web"], "metadata")["generation"] = int64(2) }, false, true},
		{"changed pin", func(m map[string]object) { nestedMap(m["web"], "spec")["digest"] = "sha256:" + strings.Repeat("b", 64) }, false, true},
		{"unavailable", func(m map[string]object) { delete(m, crd) }, false, true},
		{"not established", func(m map[string]object) { delete(m[crd], "status") }, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var live object
			if err := yaml.Unmarshal(raw, &live); err != nil {
				t.Fatal(err)
			}
			nestedMap(live, "metadata")["labels"] = object{"chomage.dev/owner": catalog.Owner, "chomage.dev/instance": instance, ApplicationLabel: "web", ApplicationUIDLabel: uid}
			live["status"] = object{"conditions": []any{object{"type": "NamesAccepted", "status": "True"}, object{"type": "Established", "status": "True"}}}
			objects := map[string]object{
				catalog.Approvals:    config(object{"_instance": instance, "web": "example.org/charts/http"}),
				catalog.Observations: config(object{"web": string(obs)}),
				"web":                {"metadata": object{"uid": uid, "generation": int64(1)}, "spec": object{"digest": digest}},
				crd:                  live,
			}
			tc.change(objects)
			selected, err := Discover(t.Context(), func(_ context.Context, api, kind, namespace, name string) (object, error) {
				want := "v1/ConfigMap/" + DefaultWorkloads
				switch name {
				case "web":
					want = APIVersion("Application") + "/Application/" + DefaultWorkloads
				case crd:
					want = "apiextensions.k8s.io/v1/CustomResourceDefinition/"
				}
				if got := api + "/" + kind + "/" + namespace; got != want {
					t.Fatalf("read %s/%s, want %s/%s", got, name, want, name)
				}
				if obj := objects[name]; obj != nil {
					return obj, nil
				}
				return nil, errors.New("unavailable")
			})
			ready := selected != nil && selected.Lookup(catalog.GroupKind{Group: "http.example.org", Kind: "HTTPMessage"}).Resource == "httpmessages"
			if ready != tc.ready || (err != nil) != tc.incomplete {
				t.Fatalf("ready = %v, error = %v", ready, err)
			}
		})
	}
}
