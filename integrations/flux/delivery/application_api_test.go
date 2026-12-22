package delivery

import (
	"context"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestApplicationAPIDelivery(t *testing.T) {
	raw, err := os.ReadFile("../../../applications/http/chart/crds/httpmessages.yaml")
	must(t, err)
	c := demo(t)
	c.Applications[intent.PlatformName] = testPlatform()
	c.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/product"}}
	app := exampleApplication()
	app.Digest = testPlatform().Digest
	c.Applications["example"] = app
	base := flux.BindingResources(c, nil, nil)
	live := map[string]obj{}
	for _, o := range base {
		live[key(o)] = serverObject(t, o)
	}
	c.ApplicationAPIs = map[string]intent.ApplicationAPI{"example": {Repository: "registry.example.org/product/example", Digest: app.Digest, Definitions: []string{string(raw)}}}
	objects := flux.BindingResources(c, nil, nil)
	plan := func(c intent.Config, objects []kubernetes.Object) (inventoryPlan, error) {
		observed := make([]obj, len(objects))
		for i, o := range objects {
			observed[i] = live[key(o)]
		}
		return compareAll(c, objects, observed)
	}
	next, err := plan(c, objects)
	must(t, err)
	groups, err := deliveryGroups(next.changes)
	must(t, err)
	if len(groups) != 3 || groups[0][0].object.Kind != "CustomResourceDefinition" || groups[1][0].object.Metadata.Name != flux.PermissionRules || !groups[2][0].apiGrant || groups[2][0].prune {
		t.Fatal("wrong API delivery order")
	}
	definition := groups[0][0].object
	if definition.Metadata.Name != "httpmessages.http.example.org" || definition.Metadata.Labels[intent.ApplicationLabel] != "example" || slices.Contains(flux.CRDNames(), definition.Metadata.Name) {
		t.Fatal("wrong definition ownership")
	}
	granted := groups[2][0].object
	if granted.Metadata.Annotations[flux.APIApproval] != `{"http.example.org":["httpmessages"]}` {
		t.Fatal("unscoped API grant")
	}
	// The policy may have been written before a prior bootstrap was interrupted.
	for i, g := range groups {
		for _, a := range g {
			live[key(a.object)] = serverObject(t, a.object)
		}
		remaining, err := plan(c, objects)
		must(t, err)
		if len(remaining.changes) != 2-i {
			t.Fatal("interrupted bootstrap did not converge")
		}
	}
	d := live[key(definition)]
	spec := child(d, "spec")
	if field(spec, "conversion", "strategy") != "None" || field(spec, "names", "listKind") != "HTTPMessageList" {
		t.Fatal("CRD defaults missing")
	}
	child(child(d, "metadata"), "labels")[intent.ApplicationLabel] = "another"
	if _, err := plan(c, objects); err == nil {
		t.Fatal("adopted a foreign CRD")
	}
	child(child(d, "metadata"), "labels")[intent.ApplicationLabel] = "example"
	version := spec["versions"].([]any)[0].(obj)
	version["schema"] = obj{}
	changed, err := plan(c, objects)
	must(t, err)
	if len(changed.changes) != 1 || !reflect.DeepEqual(changed.changes[0].patch[:2], conditional(definition, d).patch) || changed.changes[0].patch[2]["path"] != "/spec/versions/0/schema" {
		t.Fatal("unguarded schema refresh")
	}
	version["name"] = "v2"
	if _, err := plan(c, objects); err == nil {
		t.Fatal("replaced a stored version")
	}
	c.ApplicationAPIs = nil
	retired, err := plan(c, base)
	must(t, err)
	if len(retired.changes) != 2 || !slices.ContainsFunc(retired.changes, func(a action) bool { return a.apiGrant && a.prune }) {
		t.Fatal("expected scoped revocation after pruning with retained API")
	}
	live[baseRole]["rules"].([]any)[0].(obj)["verbs"] = []any{"*"}
	if _, err := plan(c, base); err == nil {
		t.Fatal("accepted drift in a protected rule")
	}
}

func TestApplicationAPIGroupConflict(t *testing.T) {
	raw, err := os.ReadFile("../../../applications/http/chart/crds/httpmessages.yaml")
	must(t, err)
	k := client{config: demo(t)}
	k.config.ApplicationAPIs = map[string]intent.ApplicationAPI{"example": {Definitions: []string{string(raw)}}}
	var servers, definitions = []any{}, []any{}
	k.request = func(_ context.Context, method, path string, _ []byte) ([]byte, error) {
		if method != "GET" {
			t.Fatal(method)
		}
		switch path {
		case "/apis/apiregistration.k8s.io/v1/apiservices":
			return encode(t, obj{"apiVersion": "apiregistration.k8s.io/v1", "kind": "APIServiceList", "metadata": obj{}, "items": servers}), nil
		case "/apis/apiextensions.k8s.io/v1/customresourcedefinitions?limit=8":
			return encode(t, obj{"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinitionList", "metadata": obj{}, "items": definitions}), nil
		default:
			t.Fatal(path)
			return nil, nil
		}
	}
	must(t, k.checkAPIGroups(t.Context()))
	servers = []any{obj{"spec": obj{"group": "http.example.org", "service": obj{}}}}
	if k.checkAPIGroups(t.Context()) == nil {
		t.Fatal("accepted aggregated API group")
	}
	servers = []any{}
	for _, o := range k.desired() {
		if o.Kind == "CustomResourceDefinition" {
			record := serverObject(t, o)
			delete(record, "apiVersion")
			definitions = []any{record}
			must(t, k.checkAPIGroups(t.Context()))
		}
	}
	definitions = []any{obj{"spec": obj{"group": "http.example.org"}}}
	if k.checkAPIGroups(t.Context()) == nil {
		t.Fatal("accepted another owner's group")
	}
}
