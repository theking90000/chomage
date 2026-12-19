package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	flux "github.com/theking90000/chomage/integrations/flux/resources"
)

const (
	baseRole       = "Role/applications/chomage-reconcile"
	baseBinding    = "RoleBinding/applications/chomage-reconcile"
	releaseRole    = "Role/applications/chomage-release"
	releaseBinding = "RoleBinding/applications/chomage-release"
	releaseSA      = "ServiceAccount/applications/chomage-release"
	helmRepo       = "HelmRepository/applications/chomage"
	gitRepo        = "GitRepository/sync/chomage"
	kustomization  = "Kustomization/sync/chomage"
	secret         = "Secret/sync/git-reader"
)

func TestCompareAll(t *testing.T) {
	c := demo(t)
	objects := flux.BindingResources(c, nil, nil)
	observed := make([]obj, len(objects))
	index := map[string]int{}
	for i, o := range objects {
		observed[i] = serverObject(t, o)
		index[key(o)] = i
	}
	plan, err := compareAll(c, objects, observed)
	must(t, err)
	if len(plan.changes) != 0 || len(plan.uids) != len(objects) {
		t.Fatal("expected a converged inventory")
	}

	child(observed[index[gitRepo]], "spec")["interval"] = "2m0s"
	want, live := encode(t, objects), encode(t, observed)
	plan, err = compareAll(c, objects, observed)
	must(t, err)
	if len(plan.changes) != 1 || key(plan.changes[0].object) != gitRepo || len(plan.changes[0].patch) != 3 {
		t.Fatal("expected one guarded interval repair")
	}
	again, err := compareAll(c, objects, observed)
	must(t, err)
	if !reflect.DeepEqual(plan, again) || !slices.Equal(want, encode(t, objects)) || !slices.Equal(live, encode(t, observed)) {
		t.Fatal("comparison changed the inventory or produced a different plan")
	}

	observed[index[baseRole]] = nil
	if plan, err := compareAll(c, objects, observed); !errors.Is(err, errRole) || len(plan.changes) != 0 || plan.uids != nil {
		t.Fatal("expected refusal with no partial plan for a missing Role under an existing binding")
	}
}

func TestForeignBindingBlocksConvergenceAndRoleCreation(t *testing.T) {
	foreign := obj{
		"metadata": obj{"namespace": "applications", "name": "rogue"},
		"roleRef":  obj{"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": releaseAccount},
	}
	k, f := fixture(t, "complete", oci)
	f.bindings = []any{foreign}
	if _, err := k.inspectAll(t.Context(), k.desired()); !errors.Is(err, errRole) || k.uids != nil {
		t.Fatal("accepted a foreign binding alongside a converged inventory")
	}

	k, f = fixture(t, "core", oci)
	f.live[releaseSA] = serverObject(t, f.expected[releaseSA])
	changes, err := k.inspectAll(t.Context(), k.desired())
	must(t, err)
	f.bindings = []any{foreign}
	if err := k.applyChanges(t.Context(), changes, nil, &Result{}); !errors.Is(err, errRole) || len(f.writes) != 0 {
		t.Fatal("a foreign binding introduced after planning could inherit the release Role")
	}
}

func TestExtendFluxRoleForClusterAccess(t *testing.T) {
	k, f := fixture(t, "complete", oci)
	rule := f.live[baseRole]["rules"].([]any)[0].(obj)
	resources := rule["resources"].([]any)
	i := slices.Index(resources, any("clusteraccesses"))
	if i < 0 {
		t.Fatal("missing ClusterAccess permission")
	}
	rule["resources"] = slices.Delete(slices.Clone(resources), i, i+1)
	changes, err := k.inspectAll(t.Context(), k.desired())
	must(t, err)
	if len(changes) != 1 || key(changes[0].object) != baseRole || len(changes[0].patch) != 4 {
		t.Fatal("expected one guarded role extension")
	}
	rule["verbs"] = []any{"*"}
	if _, err := k.inspectAll(t.Context(), k.desired()); err == nil {
		t.Fatal("accepted unrelated role drift")
	}
}

func TestCreateOrUpgradeAndIdempotence(t *testing.T) {
	for _, test := range []struct {
		name, mode, source string
		writes             int
	}{
		{"core fresh", "empty", "", 8},
		{"Helm fresh", "empty", oci, 12},
		{"core to OCI", "core", oci, 5},
		{"core to HTTPS", "core", "https://example.org/repository", 5},
		{"no op", "complete", oci, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			k, f := fixture(t, test.mode, test.source)
			ctx := t.Context()
			changes, err := k.inspectAll(ctx, k.desired())
			must(t, err)
			if len(changes) != test.writes || len(f.writes) != 0 {
				t.Fatal("incorrect plan")
			}
			var proposed []string
			for _, a := range changes {
				proposed = append(proposed, a.description())
			}
			if test.source != "" && test.writes != 0 && !strings.Contains(strings.Join(proposed, " "), test.source) {
				t.Fatal("missing chart target")
			}
			must(t, k.bindScope())
			// Activation order must be independent of observation order.
			slices.Reverse(changes)
			must(t, k.applyChanges(ctx, changes, nil, &Result{}))
			if len(f.writes) != test.writes {
				t.Fatal("wrong number of writes")
			}
			if test.mode == "core" && !slices.Equal(f.writes, []string{"create " + releaseSA, "create " + releaseRole, "create " + releaseBinding, "create " + helmRepo, "patch " + baseRole}) {
				t.Fatal("incorrect upgrade order", f.writes)
			}
			if pending, err := k.postconditions(ctx, oid); err != nil || pending != "" {
				t.Fatal("postconditions", pending, err)
			}
			again, err := k.inspectAll(ctx, k.desired())
			must(t, err)
			if len(again) != 0 || len(f.writes) != test.writes {
				t.Fatal("non-idempotent")
			}
		})
	}
}

func TestUpgradeOnlyIntactCore(t *testing.T) {
	cases := map[string]func(*fakeAPI){
		"extra rule":                      func(f *fakeAPI) { r := f.live[baseRole]; r["rules"] = append(r["rules"].([]any), obj{}) },
		"different verbs":                 func(f *fakeAPI) { f.live[baseRole]["rules"].([]any)[0].(obj)["verbs"] = []any{"get"} },
		"wildcard":                        func(f *fakeAPI) { f.live[baseRole]["rules"].([]any)[0].(obj)["resources"] = []any{"*"} },
		"missing Git binding":             func(f *fakeAPI) { delete(f.live, gitRepo) },
		"missing identity":                func(f *fakeAPI) { delete(f.live, secret) },
		"missing binding":                 func(f *fakeAPI) { delete(f.live, baseBinding) },
		"missing Role":                    func(f *fakeAPI) { delete(f.live, baseRole) },
		"missing reconciler account":      func(f *fakeAPI) { delete(f.live, "ServiceAccount/sync/chomage-reconcile") },
		"workload inheriting credentials": func(f *fakeAPI) { f.pods = []any{obj{}} },
		"wrong subject":                   func(f *fakeAPI) { f.live[baseBinding]["subjects"].([]any)[0].(obj)["namespace"] = "other" },
		"third party rule manager": func(f *fakeAPI) {
			child(f.live[baseRole], "metadata")["managedFields"].([]any)[0].(obj)["manager"] = "foreign"
		},
		"additional rule manager": func(f *fakeAPI) {
			m := child(f.live[baseRole], "metadata")
			m["managedFields"] = append(m["managedFields"].([]any), obj{"manager": "other", "fieldsV1": obj{"f:rules": obj{}}})
		},
		"unowned rules": func(f *fakeAPI) {
			m := child(f.live[baseRole], "metadata")
			delete(child(m["managedFields"].([]any)[0].(obj), "fieldsV1"), "f:rules")
		},
		"wrong owner": func(f *fakeAPI) {
			child(child(f.live[baseBinding], "metadata"), "labels")[flux.InstanceLabel] = "other"
		},
		"timing drift":           func(f *fakeAPI) { child(f.live[gitRepo], "spec")["interval"] = "2m0s" },
		"premature release role": func(f *fakeAPI) { f.live[releaseRole] = serverObject(t, f.expected[releaseRole]) },
		"external binding": func(f *fakeAPI) {
			f.bindings = []any{obj{"metadata": obj{"namespace": "applications", "name": "rogue"}, "roleRef": obj{"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": flux.Reconciler}}}
		},
		"external release binding": func(f *fakeAPI) {
			f.bindings = []any{obj{"metadata": obj{"namespace": "applications", "name": "rogue"}, "roleRef": obj{"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": releaseAccount}}}
		},
		"external SA privileges": func(f *fakeAPI) {
			f.bindings = []any{obj{"metadata": obj{"namespace": "applications", "name": "rogue"}, "roleRef": obj{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "admin"}, "subjects": []any{obj{"kind": "ServiceAccount", "name": releaseAccount, "namespace": "applications"}}}}
		},
		"implicit release SA namespace": func(f *fakeAPI) {
			f.bindings = []any{obj{"metadata": obj{"namespace": "applications", "name": "rogue"}, "roleRef": obj{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "admin"}, "subjects": []any{obj{"kind": "ServiceAccount", "name": releaseAccount}}}}
		},
		"latent release": func(f *fakeAPI) { f.releases = []any{obj{}} },
		"paginated RBAC": func(f *fakeAPI) { f.incomplete = true },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			k, f := fixture(t, "core", oci)
			edit(f)
			if _, err := k.inspectAll(t.Context(), k.desired()); err == nil || len(f.writes) != 0 {
				t.Fatal("unsafe upgrade candidate")
			}
		})
	}
}

func staged(t *testing.T) (*client, *fakeAPI, action) {
	t.Helper()
	k, f := fixture(t, "core", "https://charts.example.org/chomage")
	for _, id := range []string{releaseSA, releaseRole, releaseBinding, helmRepo} {
		f.live[id] = serverObject(t, f.expected[id])
	}
	changes, err := k.inspectAll(t.Context(), k.desired())
	must(t, err)
	if len(changes) != 1 || !changes[0].upgrade {
		t.Fatal("interrupted extension was not resumable")
	}
	must(t, k.bindScope())
	return k, f, changes[0]
}

func TestUpgradeRechecksAllEvidence(t *testing.T) {
	for _, test := range []string{"unbound", "revision", "version", "uid", "base binding", "release binding", "release role", "source", "chart", "alias", "latent", "namespace", "different cluster", "wrong rule", "redirect"} {
		t.Run(test, func(t *testing.T) {
			k, f, a := staged(t)
			switch test {
			case "unbound":
				k.bound = deliveryScope{}
			case "revision":
				k.revision = "other"
			case "version":
				child(f.live[baseRole], "metadata")["resourceVersion"] = "2"
			case "uid":
				child(f.live[baseRole], "metadata")["uid"] = k.config.Cluster.Trust.SystemUID
			case "base binding":
				delete(f.live, baseBinding)
			case "release binding":
				f.live[releaseBinding]["subjects"] = []any{}
			case "release role":
				f.live[releaseRole]["rules"] = []any{}
			case "source":
				child(child(f.live[gitRepo], "status"), "artifact")["revision"] = "other"
			case "chart":
				delete(f.live[helmRepo], "status")
			case "alias":
				f.bindings = []any{obj{"metadata": obj{"namespace": "applications", "name": "rogue"}, "roleRef": obj{"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": flux.Reconciler}}}
			case "latent":
				f.releases = []any{obj{}}
			case "namespace":
				child(f.live["Namespace//applications"], "metadata")["uid"] = k.config.Cluster.Trust.SystemUID
			case "different cluster":
				child(f.live["Namespace//kube-system"], "metadata")["uid"] = "11111111-1234-1234-1234-222222222222"
			case "wrong rule":
				a.patch[3]["value"] = obj{"verbs": []any{"*"}}
			case "redirect":
				child(f.live[helmRepo], "spec")["url"] = "https://elsewhere.invalid"
			}
			err := k.apply(t.Context(), a)
			if err == nil || len(f.writes) != 0 {
				t.Fatal("upgrade dispatched with changed state")
			}
			if (test == "source" || test == "chart") && !errors.Is(err, errSourcePending) {
				t.Fatal("stale source did not block activation", err)
			}
		})
	}
}

func TestWriteReceiptAndReadback(t *testing.T) {
	for _, test := range []string{"wrong receipt identity", "wrong receipt owner", "wrong readback UID", "missing receipt", "wrong receipt rule", "changed before write"} {
		t.Run(test, func(t *testing.T) {
			k, f, a := staged(t)
			if test == "changed before write" {
				f.live[baseRole] = serverObject(t, f.expected[baseRole])
			}
			k.request = func(ctx context.Context, method, path string, b []byte) ([]byte, error) {
				out, err := f.run(ctx, method, path, b)
				if method != "PATCH" {
					return out, err
				}
				var receipt obj
				must(t, json.Unmarshal(out, &receipt))
				switch test {
				case "wrong receipt identity":
					child(receipt, "metadata")["uid"] = k.config.Cluster.Trust.SystemUID
				case "wrong receipt owner":
					delete(child(receipt, "metadata"), "managedFields")
				case "wrong readback UID":
					child(f.live[baseRole], "metadata")["uid"] = k.config.Cluster.Trust.SystemUID
				case "missing receipt":
					return nil, nil
				case "wrong receipt rule":
					receipt["rules"] = []any{}
				}
				return encode(t, receipt), nil
			}
			if err := k.apply(t.Context(), a); err == nil {
				t.Fatal("unconfirmed change reported successful")
			}
			if len(f.writes) > 1 || test == "changed before write" && len(f.writes) != 0 {
				t.Fatal("unexpected repeat")
			}
		})
	}
}

func TestPostconditionsVerifyFullBinding(t *testing.T) {
	for _, id := range []string{releaseSA, releaseRole, releaseBinding, baseRole, baseBinding, secret, helmRepo, gitRepo, kustomization} {
		t.Run(id, func(t *testing.T) {
			k, f := fixture(t, "complete", "https://charts.example.org/chomage")
			changes, err := k.inspectAll(t.Context(), k.desired())
			must(t, err)
			if len(changes) != 0 {
				t.Fatal("unexpected drift")
			}
			child(f.live[id], "metadata")["uid"] = k.config.Cluster.Trust.SystemUID
			if _, err = k.postconditions(t.Context(), oid); err == nil {
				t.Fatal("replacement inherited verification")
			}
		})
	}
	for _, id := range []string{gitRepo, kustomization, helmRepo} {
		k, f := fixture(t, "complete", "https://charts.example.org/chomage")
		_, err := k.inspectAll(t.Context(), k.desired())
		must(t, err)
		st := child(f.live[id], "status")
		st["conditions"] = append(st["conditions"].([]any), obj{"type": "Stalled", "status": "True"})
		if msg, err := k.postconditions(t.Context(), oid); err != nil || msg == "" {
			t.Fatal("stale status reported success", id, err)
		}
		child(f.live[helmRepo], "spec")["url"] = "https://other.invalid"
		if _, err := k.postconditions(t.Context(), oid); err == nil {
			t.Fatal("pending resource masked unsafe drift")
		}
	}
}

func TestOnlyKindSpecificDefaults(t *testing.T) {
	_, f := fixture(t, "complete", oci)
	for id, o := range f.expected {
		if id == "Namespace//kube-system" {
			continue
		}
		t.Run(id, func(t *testing.T) {
			valid := f.live[id]
			original := encode(t, valid)
			if a, err := inspect(o, valid); err != nil || a != nil || !reflect.DeepEqual(original, encode(t, valid)) {
				t.Fatal("valid default rejected or mutated", err)
			}
			for _, edit := range []func(obj){
				func(m obj) { child(m, "metadata")["ownerReferences"] = []any{obj{"name": "other"}} },
				func(m obj) { child(m, "metadata")["deletionTimestamp"] = "now" },
				func(m obj) { child(m, "metadata")["annotations"] = obj{"unreviewed": "1"} },
				func(m obj) { child(m, "metadata")["managedFields"] = nil },
				func(m obj) { m["apiVersion"] = "other.io/v1" },
				func(m obj) { m["other"] = marker },
			} {
				doc := serverObject(t, o)
				edit(doc)
				if _, err := inspect(o, doc); err == nil || strings.Contains(err.Error(), marker) {
					t.Fatal("foreign object accepted or disclosed")
				}
			}
			if !fluxKind(o.Kind) {
				return
			}
			for key, val := range map[string]any{"suspend": false, "force": false, "wait": false, "timeout": "60s", "provider": "generic", "insecure": true, "secretRef": obj{"name": "other"}} {
				doc := serverObject(t, o)
				spec := child(doc, "spec")
				if _, exists := spec[key]; exists {
					continue
				}
				spec[key] = val
				if _, err := inspect(o, doc); err == nil {
					t.Fatal("kind accepted an unrecognized default", key)
				}
			}
		})
	}
}
