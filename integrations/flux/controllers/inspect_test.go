package controllers

import (
	"errors"
	"testing"
)

func TestStorageVersion(t *testing.T) {
	v1 := object{"name": "v1", "served": true, "storage": false}
	v2 := object{"name": "v2", "served": true, "storage": true}
	for _, versions := range [][]any{{v1, v2}, {v2, v1}} {
		if got, err := storageVersion(object{"versions": versions}); err != nil || got != "v2" {
			t.Fatalf("selected %q, %v", got, err)
		}
	}
	for name, versions := range map[string][]any{
		"missing":     nil,
		"no storage":  {v1},
		"unserved":    {v1, object{"name": "v2", "served": false, "storage": true}},
		"ambiguous":   {v2, object{"name": "v3", "served": true, "storage": true}},
		"duplicate":   {v2, object{"name": "v2", "served": true, "storage": false}},
		"non-boolean": {v2, object{"name": "v3", "served": true, "storage": "false"}},
		"malformed":   {v2, "v1"},
		"path":        {object{"name": "v1/../v2", "served": true, "storage": true}},
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := storageVersion(object{"versions": versions}); !errors.Is(err, errExport) || got != "" {
				t.Fatal("accepted invalid CRD versions")
			}
		})
	}
}

// Exercise the entire version selection and list validation path even when
// the local Flux executable is unavailable.
func TestEmptyResourcesUsesPinnedStorageVersion(t *testing.T) {
	k := fresh()
	crd := object{
		"kind": "CustomResourceDefinition",
		"spec": object{
			"group": "demo.example.org",
			"names": object{"kind": "Example", "plural": "examples"},
			"versions": []any{
				object{"name": "v1", "served": false, "storage": false},
				object{"name": "v3beta1", "served": true, "storage": true},
			},
		},
	}
	k.live["CustomResourceDefinition/examples.demo.example.org"] = crd
	if items, err := resourcesFor(t.Context(), k, crd); err != nil || len(items) != 0 {
		t.Fatal(err)
	}
	for _, path := range []string{"/apis/", "/apis/demo.example.org/v3beta1", "/api//pods"} {
		if _, err := list(t.Context(), k, path, "Example"); !errors.Is(err, errAPI) {
			t.Fatal("accepted malformed API path")
		}
	}
	for _, group := range []string{"", "demo.example.org/../other", "demo..org"} {
		child(crd, "spec")["group"] = group
		if _, err := resourcesFor(t.Context(), k, crd); !errors.Is(err, errExport) {
			t.Fatal("accepted invalid CRD group")
		}
	}
}

func TestHelmReleaseGate(t *testing.T) {
	docs := resources(t, true)
	c := withApplication(t, synthetic())
	for _, tc := range []struct {
		name  string
		reply func(object) (object, error)
		want  error
	}{
		{"unavailable", func(object) (object, error) { return nil, errAPI }, errAPI},
		{"wrong list version", func(o object) (object, error) {
			o["apiVersion"] = "helm.toolkit.fluxcd.io/v1"
			return o, nil
		}, errAPI},
		{"wrong item version", func(o object) (object, error) {
			o["items"] = []any{object{"apiVersion": "helm.toolkit.fluxcd.io/v1", "metadata": object{"name": "old"}}}
			return o, nil
		}, errAPI},
		{"incomplete", func(o object) (object, error) {
			child(o, "metadata")["continue"] = "another-page"
			return o, nil
		}, errAPI},
		{"existing reconciliation", func(o object) (object, error) {
			o["items"] = []any{object{"metadata": object{"name": "existing", "namespace": "other"}}}
			return o, nil
		}, errForeign},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := fresh()
			k.evidence.Machines["hub"].Memory.RequestedMiB = 900
			k.helmReply = tc.reply
			opts := Options{Helm: true, Authorize: approve}
			r, err := install(t.Context(), k, c, opts, docs)
			if !errors.Is(err, tc.want) || r.Verified || k.helmReads != 1 {
				t.Fatal("ignored HelmRelease inventory or tried another version", err)
			}
			firstBinding := "ClusterRoleBinding/cluster-reconciler-flux-system"
			if len(k.created) >= len(docs) || id(docs[len(k.created)]) != firstBinding || len(k.preview) != len(k.created) {
				t.Fatal("advanced past the first privilege gate")
			}
			// A second attempt must refuse the same inventory before any
			// authorization or mutation, even when resuming an owned prefix.
			n := len(k.created)
			if _, err := install(t.Context(), k, c, Options{Helm: true}, docs); !errors.Is(err, tc.want) ||
				k.helmReads != 2 || len(k.created) != n || len(k.preview) != n {
				t.Fatal("resumed without a verified empty inventory", err)
			}
		})
	}
}
