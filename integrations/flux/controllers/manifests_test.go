package controllers

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/distribution"
)

const systemUID = "12345678-9abc-4def-b012-3456789abcde"

func resources(t *testing.T, helm bool) []object {
	t.Helper()

	docs, err := export(t.Context(), systemUID, helm)
	if err != nil {
		t.Fatal(err)
	}
	return docs
}

func TestEmbeddedControllers(t *testing.T) {
	for _, helm := range []bool{false, true} {
		docs := resources(t, helm)
		want := []string{"source-controller", "kustomize-controller"}
		if helm {
			want = append(want, "helm-controller")
		}
		var got []string
		for _, o := range docs {
			switch o["kind"] {
			case "ClusterRoleBinding":
				for _, item := range array(o, "subjects") {
					s := item.(object)
					if !slices.Contains(want, field(s, "name")) || child(o, "roleRef")["name"] == "cluster-admin" && s["name"] == "source-controller" {
						t.Fatal("bound a dormant or unintended privileged account")
					}
				}
			case "Deployment":
				got = append(got, name(o))
				pod := child(o, "spec", "template", "spec")
				tolerations := array(pod, "tolerations")
				if len(tolerations) != 1 || tolerations[0].(object)["key"] != "node-role.kubernetes.io/control-plane" {
					t.Fatal("unexpected taint tolerance")
				}
				c := array(pod, "containers")[0].(object)
				if child(c, "resources", "requests")["memory"] != "64Mi" || !strings.HasPrefix(field(c, "image"), "ghcr.io/fluxcd/"+name(o)+":v") {
					t.Fatal("unexpected resource or image")
				}
				if name(o) != "source-controller" && !slices.Contains(array(c, "args"), any("--default-service-account=default")) {
					t.Fatal("missing default service account")
				}
			}
		}
		if !slices.Equal(got, want) || id(docs[0]) != "Namespace/flux-system" || docs[len(docs)-1]["kind"] != "Deployment" {
			t.Fatal("unexpected controller set or order")
		}
	}
}

func TestRejectModifiedExport(t *testing.T) {
	raw := bytes.Repeat([]byte("kind: Deployment\n"), 12)
	if _, err := decode(raw, systemUID, baseHash, 22, false); err == nil {
		t.Fatalf("accepted modified manifest %s", fmt.Sprintf("%x", sha256.Sum256(raw)))
	}
}

func TestUpdaterImageAPIs(t *testing.T) {
	if !distribution.Includes("updater") {
		t.Skip("updater omitted")
	}
	docs, err := manifests(t.Context(), systemUID, true)
	if err != nil {
		t.Fatal(err)
	}
	c := withApplication(t, synthetic())
	opts := Options{Helm: true, Authorize: approve}
	for _, helm := range []bool{false, true} {
		k := ownedBase(t, c, resources(t, helm), true)
		const policy = "CustomResourceDefinition/imagepolicies.image.toolkit.fluxcd.io"
		const repo = "CustomResourceDefinition/imagerepositories.image.toolkit.fluxcd.io"
		want := []string{"create " + repo}
		if helm {
			// The CRDs can be added to a running Helm installation.
			k.foreign = "HelmRelease"
			want = []string{"create " + policy, "create " + repo}
		} else {
			// Interrupt enrollment after the first image CRD.
			k.intercept = func(o object, dry bool) error {
				if id(o) == repo && !dry {
					return errAPI
				}
				return nil
			}
			if _, err := install(t.Context(), k, c, opts, docs); err == nil || k.live[policy] == nil || k.live[repo] != nil {
				t.Fatalf("expected partial installation, got %v, %v", k.created, err)
			}
			k.intercept = nil
		}
		got, err := install(t.Context(), k, c, opts, docs)
		if err != nil || !got.Verified || !slices.Equal(got.Applied, want) {
			t.Fatalf("resume: %+v, %v", got, err)
		}
		got, err = install(t.Context(), k, c, opts, docs)
		if err != nil || !got.Verified || len(got.Applied) != 0 {
			t.Fatalf("repeat: %+v, %v", got, err)
		}
	}
}

func TestCriticalPodQuantity(t *testing.T) {
	quota := func(pods any) object {
		return object{"spec": object{"hard": object{"pods": pods}}}
	}
	for _, got := range []any{"1000", "1k", "1K", "1001", "999", "1Ki", 1000.0, nil} {
		if equivalent(quota("1000"), quota(got), "ResourceQuota") != (got == "1k" || got == "1000") {
			t.Fatalf("unexpected quota comparison for %v", got)
		}
	}
	if equivalent(quota("1000"), quota("1k"), "OtherKind") || equivalent(quota("999"), quota("1k"), "ResourceQuota") {
		t.Fatal("allowed normalization outside the pinned pod quota")
	}
}
