package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/theking90000/chomage/applications/core/api"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestPublisherApproval(t *testing.T) {
	const group = "http.chomage.dev"
	k, _ := fixture(t, "empty", false)
	r := coreapi.Registry{Repository: "registry.example.org/project"}
	k.config.Registries = map[string]coreapi.Registry{"packages": r}
	approval := func() kubernetes.Object {
		for _, o := range k.desired() {
			if o.Kind == "ConfigMap" && o.Metadata.Name == coreapi.RegistryApprovals {
				return o
			}
		}
		t.Fatal("missing approvals")
		return kubernetes.Object{}
	}
	ordinary := approval()
	r.RuntimeRules = []coreapi.RuntimeRule{{APIGroups: []string{coreapi.Group}, Resources: []string{"machines"}, Verbs: []string{"get"}}}
	k.config.Registries["packages"] = r
	reads := approval()
	for _, tc := range []struct {
		before, after kubernetes.Object
		verb          string
	}{{ordinary, reads, "delegate"}, {reads, ordinary, "withdraw"}} {
		change, err := compareObject(k.config, tc.after, serverObject(t, tc.before))
		if err != nil || change == nil || !strings.Contains(change.description(), tc.verb+" declaration reads for every chart in Registry/packages") || !strings.Contains(change.description(), "machines") {
			t.Fatal("missing read scope", change, err)
		}
	}
	r.RuntimeRules = nil
	r.APIGroups = map[string]string{group: "charts/http"}
	k.config.Registries["packages"] = r
	approved := approval()
	change, err := compareObject(k.config, approved, serverObject(t, ordinary))
	if err != nil || change == nil || !strings.Contains(change.description(), "delegate "+group+" to Registry/packages oci://"+r.Repository+"/charts/http") {
		t.Fatal("missing review of delegated source", change, err)
	}
	var inventory []obj = []obj{}
	var incomplete, unavailable bool
	k.request = func(_ context.Context, method, path string, _ []byte) ([]byte, error) {
		if method != "GET" {
			return nil, errors.New("unexpected write")
		}
		if strings.HasSuffix(path, "/apiservices") {
			return encode(t, obj{"apiVersion": "apiregistration.k8s.io/v1", "kind": "APIServiceList", "metadata": obj{}, "items": []obj{{"metadata": obj{"name": "v1."}}}}), nil
		}
		if unavailable {
			return nil, errors.New("unavailable")
		}
		meta := obj{}
		if incomplete {
			meta["continue"] = "more"
		}
		return encode(t, obj{"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinitionList", "metadata": meta, "items": inventory}), nil
	}
	check := func(want bool) {
		t.Helper()
		if err := k.unusedGroups(t.Context(), *change); (err == nil) != want {
			t.Fatalf("available = %v, error %v", want, err)
		}
	}
	check(true)
	incomplete = true
	check(false)
	incomplete = false
	unavailable = true
	check(false)
	unavailable = false
	inventory = []obj{{"metadata": obj{"name": "httpmessages." + group}, "spec": obj{"group": group}}}
	check(false)
	revoke, err := compareObject(k.config, ordinary, serverObject(t, approved))
	if err != nil || revoke == nil || !strings.Contains(revoke.description(), "withdraw "+group) || k.unusedGroups(t.Context(), *revoke) != nil {
		t.Fatal("could not withdraw without deleting retained definitions", err)
	}
	r.APIGroups[group] = "other"
	if _, err := compareObject(k.config, approval(), serverObject(t, approved)); err == nil {
		t.Fatal("transferred ownership")
	}
	r.APIGroups[group] = "charts/http"
	r.Repository = "registry.example.org/substituted"
	k.config.Registries["packages"] = r
	if _, err := compareObject(k.config, approval(), serverObject(t, approved)); err == nil {
		t.Fatal("redirected approved source")
	}
}

func TestPublisherLifecycle(t *testing.T) {
	ctx := t.Context()
	k, api := fixture(t, "complete", true)
	k.config.Applications[coreapi.PlatformName] = testPlatform()
	for _, o := range k.desired() {
		api.expected[key(o)] = o
		api.live[key(o)] = serverObject(t, o)
		for _, prior := range []func(kubernetes.Object) (kubernetes.Object, bool){flux.BeforeDelegation, flux.BeforePackageResolution} {
			previous, ok := prior(o)
			if !ok {
				continue
			}
			old := serverObject(t, previous)
			if a, err := compareObject(k.config, o, old); err != nil || a == nil || a.patch[2]["path"] != "/spec" {
				t.Fatal("cannot upgrade previous guard", key(o), err)
			}
			child(old, "spec")["failurePolicy"] = "Ignore"
			if _, err := compareObject(k.config, o, old); err == nil {
				t.Fatal("accepted unrelated drift", key(o))
			}
		}
	}
	api.platformChildren(k)
	delete(api.live, "ValidatingAdmissionPolicy//"+flux.PublisherPolicy)
	delete(api.live, "ValidatingAdmissionPolicyBinding//"+flux.PublisherPolicy)
	api.releases = []any{obj{"metadata": obj{"name": "web"}}}
	reg := k.config.Registries["packages"]
	reg.APIGroups = map[string]string{"http.chomage.dev": "charts/http"}
	id := reg.Publisher(coreapi.Package{Registry: "packages", Name: "charts/http"})
	k.config.Registries["packages"] = reg
	must(t, k.bindScope())
	for _, o := range k.desired() {
		api.expected[key(o)] = o
	}
	s := kubernetes.Resource("source.toolkit.fluxcd.io/v1", "OCIRepository", coreapi.DefaultWorkloads, id, nil)
	api.expected[key(s)] = s
	lists := map[string][2]string{
		"/apis/apiextensions.k8s.io/v1/customresourcedefinitions":                                         {"apiextensions.k8s.io/v1", "CustomResourceDefinitionList"},
		"/apis/apiregistration.k8s.io/v1/apiservices":                                                     {"apiregistration.k8s.io/v1", "APIServiceList"},
		"/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/chomage-apps/kustomizations":                     {"kustomize.toolkit.fluxcd.io/v1", "KustomizationList"},
		"/api/v1/namespaces/chomage-apps/pods?fieldSelector=spec.serviceAccountName%3D" + id + "&limit=1": {"v1", "PodList"},
	}
	first, interrupt := context.WithCancel(ctx)
	defer interrupt()
	var enforcing, allowControl bool
	k.request = func(ctx context.Context, method, path string, b []byte) ([]byte, error) {
		if method == "POST" && path == "/apis/apiextensions.k8s.io/v1/customresourcedefinitions?dryRun=All&fieldManager="+manager {
			if api.live["ValidatingAdmissionPolicyBinding//"+flux.PublisherPolicy] == nil || api.live["ClusterRoleBinding//"+id] != nil {
				t.Fatal("unsafe publisher grant order")
			}
			var crd obj
			must(t, json.Unmarshal(b, &crd))
			claim := field(crd, "metadata", "labels", coreapi.PublisherLabel)
			if !enforcing {
				if claim != id {
					t.Fatal("probe did not claim the intended publisher")
				}
				interrupt() // admission has not propagated
				return b, nil
			}
			if claim != "" || !allowControl {
				return nil, apierrors.NewForbidden(schema.GroupResource{}, "", errors.New("denied"))
			}
			return b, nil
		}
		if list, ok := lists[path]; method == "GET" && ok {
			return encode(t, obj{"kind": list[1], "apiVersion": list[0], "metadata": obj{}, "items": []obj{}}), nil
		}
		return api.run(ctx, method, path, b)
	}
	changes, err := k.inspectAll(ctx, k.desired())
	if err != nil || len(changes) != 5 {
		t.Fatal("expected approval, admission, account, and binding", len(changes), err)
	}
	if err := k.applyChanges(first, changes, nil, &Result{}); !errors.Is(err, context.Canceled) {
		t.Fatal("granted before admission propagated", err)
	}
	changes, err = k.inspectAll(ctx, k.desired())
	if err != nil || len(changes) != 1 || key(changes[0].object) != "ClusterRoleBinding//"+id {
		t.Fatal("only the unbound publisher should remain", err)
	}
	enforcing = true
	if err := k.applyChanges(ctx, changes, nil, &Result{}); err == nil || api.live["ClusterRoleBinding//"+id] != nil {
		t.Fatal("resumed without a successful control probe")
	}
	allowControl = true
	must(t, k.applyChanges(ctx, changes, nil, &Result{}))
	if remaining, err := k.inspectAll(ctx, k.desired()); err != nil || len(remaining) != 0 {
		t.Fatal("did not converge", err)
	}

	reg.APIGroups = nil
	k.config.Registries["packages"] = reg
	must(t, k.bindScope())
	plan := func() ([]action, error) {
		live, err := k.grantInventory(ctx)
		if err != nil {
			return nil, err
		}
		p := permissionPlan{}
		err = k.retirePublishers(ctx, live, &p)
		return p.remove, err
	}
	// Removals are applied in reverse order.
	if remove, err := plan(); err != nil || len(remove) != 2 || remove[1].object.Kind != "ClusterRoleBinding" {
		t.Fatal("wrong retirement plan", err)
	}
	delete(api.live, "ClusterRoleBinding//"+id)
	if remove, err := plan(); err != nil || len(remove) != 1 || remove[0].object.Kind != "ServiceAccount" {
		t.Fatal("interrupted retirement", err)
	}
	delete(child(child(api.live["ServiceAccount/chomage-apps/"+id], "metadata"), "labels"), flux.InstanceLabel)
	if _, err := plan(); err == nil {
		t.Fatal("would retire a foreign principal")
	}
}
