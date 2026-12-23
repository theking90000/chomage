package delivery

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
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
