package controllers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/observe"
)

func TestRefuseBeforeMutation(t *testing.T) {
	docs := resources(t, false)
	for name, damage := range map[string]func(*fake){
		"wrong namespace UID":      func(k *fake) { k.uid = "another" },
		"wrong observed UID":       func(k *fake) { k.evidence.SystemUID = "another" },
		"unknown node":             func(k *fake) { delete(k.evidence.Machines, "hub") },
		"etcd unhealthy":           func(k *fake) { k.evidence.HealthyVoters = 0 },
		"wrong Kubernetes version": func(k *fake) { k.evidence.Kubernetes = "v1.36.0" },
		"Flux upgrade":             func(k *fake) { k.evidence.Flux.Version = "v2.10.1" },
		"partial deployment list":  func(k *fake) { k.partial = "Deployment" },
		"insufficient memory":      func(k *fake) { k.evidence.Machines["hub"].Memory.RequestedMiB = 1163 },
	} {
		t.Run(name, func(t *testing.T) {
			k := fresh()
			damage(k)
			if _, err := install(t.Context(), k, synthetic(), Options{Authorize: approve}, docs); err == nil || len(k.created)+len(k.preview) != 0 {
				t.Fatal("invalid cluster accepted")
			}
		})
	}
}

func TestRefuseConcurrentChanges(t *testing.T) {
	docs := resources(t, false)
	t.Run("identity changed during authorization", func(t *testing.T) {
		k := fresh()
		confirm := func(intent.Config, []string) bool { k.uid = "other"; return true }
		if _, err := install(t.Context(), k, synthetic(), Options{Authorize: confirm}, docs); !errors.Is(err, errIdentity) || len(k.created) != 0 {
			t.Fatal("stale authorization")
		}
	})
	t.Run("identity changed during preview", func(t *testing.T) {
		k := fresh()
		k.intercept = func(_ object, dry bool) error {
			if dry {
				k.uid = "other"
			}
			return nil
		}
		if _, err := install(t.Context(), k, synthetic(), Options{Authorize: approve}, docs); !errors.Is(err, errIdentity) || len(k.created) != 0 {
			t.Fatal("stale UID")
		}
	})
	t.Run("admission changes privileges", func(t *testing.T) {
		k := fresh()
		k.intercept = func(o object, dry bool) error {
			if dry && o["kind"] == "ClusterRoleBinding" {
				o["subjects"] = append(array(o, "subjects"), object{"kind": "User", "name": "rogue"})
			}
			return nil
		}
		if _, err := install(t.Context(), k, synthetic(), Options{Authorize: approve}, docs); !errors.Is(err, errForeign) || k.live["ClusterRoleBinding/cluster-reconciler-flux-system"] != nil {
			t.Fatal("admitted an altered binding", err)
		}
	})
}

func TestRefuseForeignOrAlteredPartialInstall(t *testing.T) {
	docs := resources(t, false)
	for name, damage := range map[string]func(*fake){
		"namespace without owner": func(k *fake) { delete(child(k.live["Namespace/flux-system"], "metadata"), "managedFields") },
		"forged manager": func(k *fake) {
			array(child(k.live["Namespace/flux-system"], "metadata"), "managedFields")[0].(object)["manager"] = "other"
		},
		"foreign schema": func(k *fake) {
			child(k.live["CustomResourceDefinition/gitrepositories.source.toolkit.fluxcd.io"], "spec")["scope"] = "Cluster"
		},
		"unrelated namespace": func(k *fake) {
			child(k.live["Namespace/flux-system"], "metadata")["uid"] = "11111111-2222-4333-8444-555555555555"
		},
		"deleting": func(k *fake) {
			child(k.live["Namespace/flux-system"], "metadata")["deletionTimestamp"] = "2030-01-01T00:00:00Z"
		},
		"hole": func(k *fake) { delete(k.live, "Service/source-controller") },
		"extra subject": func(k *fake) {
			o := k.live["ClusterRoleBinding/cluster-reconciler-flux-system"]
			o["subjects"] = append(array(o, "subjects"), object{"kind": "User", "name": "rogue"})
		},
		"extra permission": func(k *fake) {
			o := k.live["ClusterRole/crd-controller-flux-system"]
			o["rules"] = append(array(o, "rules"), object{"verbs": []any{"*"}})
		},
		"host network": func(k *fake) {
			child(k.live["Deployment/source-controller"], "spec", "template", "spec")["hostNetwork"] = true
		},
		"existing source":         func(k *fake) { k.foreign = "GitRepository" },
		"unknown pod":             func(k *fake) { k.foreign = "Pod" },
		"foreign service account": func(k *fake) { k.foreign = "ServiceAccount" },
	} {
		t.Run(name, func(t *testing.T) {
			k := fresh()
			var uid string
			for _, doc := range docs[:len(docs)-1] {
				o, err := k.create(t.Context(), bind(doc, uid), false)
				if err != nil {
					t.Fatal(err)
				}
				if uid == "" {
					uid = field(child(o, "metadata"), "uid")
				}
			}
			damage(k)
			if _, err := install(t.Context(), k, synthetic(), Options{Authorize: approve}, docs); !errors.Is(err, errForeign) || len(k.created) != len(docs)-1 || len(k.preview) != 0 {
				t.Fatal("resumed untrusted state", err)
			}
		})
	}
}

func TestRunRequiresPinnedCLIAndExplicitProfiles(t *testing.T) {
	c := synthetic()
	dir := t.TempDir()
	t.Setenv("KUBECONFIG", filepath.Join(dir, "kubeconfig"))
	t.Setenv("TALOSCONFIG", filepath.Join(dir, "talosconfig"))
	if _, err := (client{c: c}).get(t.Context(), "/api/v1/namespaces/kube-system"); !errors.Is(err, observe.ErrProfile) {
		t.Fatal("used an implicit profile")
	}
	if _, err := Run(t.Context(), intent.Config{}, Options{}); !errors.Is(err, errPlatform) {
		t.Fatal("accepted unbound inventory")
	}
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "flux"), []byte("#!/bin/sh\necho 'flux version 2.10.1'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(t.Context(), c, Options{}); !errors.Is(err, errExport) {
		t.Fatal("accepted wrong CLI")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := command(ctx, "flux", nil, nil, "--version"); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation")
	}
}
