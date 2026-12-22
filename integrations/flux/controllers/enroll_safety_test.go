package controllers

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

func TestEnrollmentRequiresExactBase(t *testing.T) {
	c := withApplication(t, synthetic())
	base, target := resources(t, false), resources(t, true)
	for name, damage := range map[string]func(*fake){
		"unknown controllers": func(k *fake) { k.evidence.Flux.Observed = false },
		"wrong release":       func(k *fake) { k.evidence.Flux.Version = "v2.10.1" },
		"unhealthy base":      func(k *fake) { k.evidence.Flux.KustomizeReady = false },
		"missing source":      func(k *fake) { delete(k.live, "Deployment/source-controller") },
		"pending schema":      func(k *fake) { delete(k.live["CustomResourceDefinition/buckets.source.toolkit.fluxcd.io"], "status") },
		"extra subject": func(k *fake) {
			b := k.live[helmCRB]
			b["subjects"] = append(array(b, "subjects"), object{"kind": "User", "name": "rogue"})
		},
		"changed role": func(k *fake) { child(k.live[helmCRB], "roleRef")["name"] = "cluster-admin" },
		"foreign subjects owner": func(k *fake) {
			m := child(k.live[adminCRB], "metadata")
			m["managedFields"] = append(array(m, "managedFields"), object{"manager": "other", "fieldsV1": object{"f:subjects": object{}}})
		},
		"unowned subjects": func(k *fake) {
			m := child(k.live[helmCRB], "metadata")
			delete(child(array(m, "managedFields")[0].(object), "fieldsV1"), "f:subjects")
		},
		"unknown capacity": func(k *fake) {
			m := k.evidence.Machines["hub"]
			m.Memory = nil
			k.evidence.Machines["hub"] = m
		},
		"short one MiB":              func(k *fake) { k.evidence.Machines["hub"].Memory.RequestedMiB = 1227 },
		"unrelated pod":              func(k *fake) { k.foreign = "Pod" },
		"other source":               func(k *fake) { k.foreign = "GitRepository" },
		"incomplete inventory":       func(k *fake) { k.partial = "Bucket" },
		"unrelated chart repository": func(k *fake) { k.foreign = "HelmRepository" },
		"partial binding":            func(k *fake) { delete(k.live, "Kustomization/chomage") },
		"unknown Git owner":          func(k *fake) { delete(child(k.live["GitRepository/chomage"], "metadata"), "managedFields") },
		"unowned target namespace": func(k *fake) {
			m := child(k.live["Kustomization/chomage"], "metadata")
			delete(child(array(m, "managedFields")[0].(object), "fieldsV1", "f:spec"), "f:targetNamespace")
		},
		"other URL": func(k *fake) {
			child(k.live["GitRepository/chomage"], "spec")["url"] = "ssh://git@example.org/another.git"
		},
		"extra privilege": func(k *fake) { child(k.live["Kustomization/chomage"], "spec")["force"] = true },
		"other mapping":   func(k *fake) { child(k.live["Kustomization/chomage"], "spec")["patches"] = []any{} },
		"premature Helm account": func(k *fake) {
			for _, doc := range target {
				if id(doc) == helmSA {
					_, _ = k.create(t.Context(), bind(doc, field(child(k.live["Namespace/"+namespace], "metadata"), "uid")), false)
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			k := ownedBase(t, c, base, true)
			damage(k)
			n := len(k.created)
			opts := Options{Helm: true, Authorize: func(instance.Config, []string) bool {
				t.Fatal("requested authority over untrusted state")
				return false
			}}
			if _, err := enroll(t.Context(), k, c, opts, base, target, k.controllers()); err == nil || len(k.created) != n || len(k.preview) != 0 {
				t.Fatal("accepted untrusted base")
			}
		})
	}
}

func TestEnrollmentRequiresExactExportDelta(t *testing.T) {
	c := withApplication(t, synthetic())
	base, target := resources(t, false), resources(t, true)
	for key, alter := range map[string]func(object){
		helmCRB:                        func(doc object) { doc["subjects"] = array(doc, "subjects")[:1] },
		adminCRB:                       func(doc object) { child(doc, "roleRef")["name"] = "other" },
		"Deployment/source-controller": func(doc object) { child(doc, "spec")["replicas"] = float64(2) },
		"Service/source-controller":    func(doc object) { delete(child(doc, "metadata", "annotations"), exportAnnotation) },
		helmDeployment:                 func(doc object) { child(doc, "metadata")["name"] = "another" },
	} {
		t.Run(key, func(t *testing.T) {
			changed := slices.Clone(target)
			for i, doc := range changed {
				if id(doc) == key {
					changed[i] = clone(doc)
					alter(changed[i])
				}
			}
			if _, err := derive(c, base, changed); !errors.Is(err, errExport) {
				t.Fatal("accepted a different export delta")
			}
		})
	}
	if _, err := (client{}).grant(t.Context(), "ClusterRoleBinding/other", nil, false); !errors.Is(err, errAPI) {
		t.Fatal("accepted a patch outside the two bindings")
	}
}

func TestEnrollmentRechecksAuthorization(t *testing.T) {
	c := withApplication(t, synthetic())
	base, target := resources(t, false), resources(t, true)
	for name, change := range map[string]func(*fake){
		"resource version":     func(k *fake) { child(k.live[adminCRB], "metadata")["resourceVersion"] = "9" },
		"recreated binding":    func(k *fake) { child(k.live[helmCRB], "metadata")["uid"] = systemUID },
		"recreated Git source": func(k *fake) { child(k.live["GitRepository/chomage"], "metadata")["uid"] = systemUID },
		"recreated controller": func(k *fake) { child(k.live["Deployment/source-controller"], "metadata")["uid"] = systemUID },
		"cancelled cluster":    func(k *fake) { k.uid = "another" },
		"capacity changed":     func(k *fake) { k.evidence.Machines["hub"].Memory.RequestedMiB = 1227 },
	} {
		t.Run(name, func(t *testing.T) {
			k := ownedBase(t, c, base, true)
			opts := Options{Helm: true, Authorize: func(instance.Config, []string) bool { change(k); return true }}
			if _, err := enroll(t.Context(), k, c, opts, base, target, k.controllers()); err == nil || len(k.created)+len(k.preview) != 0 {
				t.Fatal("used stale authorization")
			}
		})
	}
}

func TestEnrollmentStopsBeforePrivilegeOrActivation(t *testing.T) {
	c := withApplication(t, synthetic())
	base, target := resources(t, false), resources(t, true)
	for _, tc := range []struct {
		name, key string
		change    func(*fake, object)
		want      int
	}{
		{"admitted extra subject", helmCRB, func(_ *fake, o object) {
			o["subjects"] = append(array(o, "subjects"), object{"kind": "User", "name": "unexpected"})
		}, 2},
		{"changed resource version", adminCRB, func(k *fake, _ object) { child(k.live[adminCRB], "metadata")["resourceVersion"] = "44" }, 3},
		{"substituted service account", adminCRB, func(k *fake, _ object) { child(k.live[helmSA], "metadata")["uid"] = systemUID }, 3},
		{"waiting release", helmDeployment, func(k *fake, _ object) { k.foreign = "HelmRelease" }, 4},
		{"wrong deployment", helmDeployment, func(_ *fake, o object) { child(o, "spec", "template", "spec")["hostNetwork"] = true }, 4},
		{"lost ownership", helmCRB, func(_ *fake, o object) { delete(child(o, "metadata"), "managedFields") }, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := ownedBase(t, c, base, false)
			k.intercept = func(o object, dry bool) error {
				if dry && id(o) == tc.key {
					tc.change(k, o)
				}
				return nil
			}
			r, err := enroll(t.Context(), k, c, Options{Helm: true, Authorize: approve}, base, target, k.controllers())
			if err == nil || r.Verified || len(k.created) != tc.want || len(r.Applied) != tc.want {
				t.Fatal("unsafe activation", err, r, k.created)
			}
		})
	}
}

func TestLostGrantReplyIsNeverRetriedOrRolledBack(t *testing.T) {
	c := withApplication(t, synthetic())
	base, target := resources(t, false), resources(t, true)
	k := ownedBase(t, c, base, true)
	k.intercept = func(o object, dry bool) error {
		if !dry && id(o) == adminCRB {
			k.live[adminCRB] = clone(o)
			k.created = append(k.created, adminCRB)
			return errAPI
		}
		return nil
	}
	r, err := enroll(t.Context(), k, c, Options{Helm: true, Authorize: approve}, base, target, k.controllers())
	if !errors.Is(err, errAPI) || r.Verified || len(r.Applied) != 3 || !slices.Equal(k.created, []string{helmCRD, helmSA, helmCRB, adminCRB}) {
		t.Fatal("ambiguous response was retried or confirmed", err, r)
	}
	c.Applications = nil
	if _, err := install(t.Context(), k, c, Options{Authorize: approve}, base); !errors.Is(err, errForeign) || len(k.created) != 4 {
		t.Fatal("automatic rollback of a partial cluster-admin grant")
	}
	c = withApplication(t, c)
	k.intercept = nil
	r, err = enroll(t.Context(), k, c, Options{Helm: true, Authorize: func(_ instance.Config, ops []string) bool {
		return len(ops) == 1 && strings.Contains(ops[0], "with cluster-admin")
	}}, base, target, k.controllers())
	if err != nil || !r.Verified || len(r.Applied) != 1 || len(k.created) != 5 || k.created[4] != helmDeployment {
		t.Fatal("did not resume at the observed state", err, r)
	}
}

func TestPendingEnrollmentNeverBypassesSchema(t *testing.T) {
	c := withApplication(t, synthetic())
	base, target := resources(t, false), resources(t, true)
	k := ownedBase(t, c, base, false)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	k.intercept = func(o object, dry bool) error {
		if !dry && id(o) == helmCRD {
			delete(o, "status")
			cancel()
		}
		return nil
	}
	if _, err := enroll(ctx, k, c, Options{Helm: true, Authorize: approve}, base, target, k.controllers()); !errors.Is(err, context.Canceled) || len(k.created) != 1 {
		t.Fatal("ignored cancellation", err)
	}
	r, err := enroll(t.Context(), k, c, Options{Helm: true, PlanOnly: true}, base, target, k.controllers())
	if err != nil || r.Verified || !strings.Contains(r.Pending, helmCRD) || len(k.created) != 1 || len(k.preview) != 1 {
		t.Fatal("did not report pending schema", err, r)
	}
}
