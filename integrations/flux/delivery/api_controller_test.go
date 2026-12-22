package delivery

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestAPIControllerGrant(t *testing.T) {
	raw, err := os.ReadFile("../../../applications/http/chart/crds/httpmessages.yaml")
	must(t, err)
	c := demo(t)
	c.Applications["welcome"] = intent.Application{Namespace: intent.IsolatedNamespace}
	k := client{config: c, uids: map[string]string{}}
	live := map[string]obj{}
	apps := map[string]string{"welcome": "11223344-5566-7788-9900-aabbccddeeff"}
	plan := func() permissionPlan {
		t.Helper()
		var p permissionPlan
		must(t, k.planAPIControllers(apps, live, &p))
		return p
	}
	if len(plan().apply) != 0 {
		t.Fatal("missing observations granted controller access")
	}
	selectSchema := func(schema string) {
		t.Helper()
		k.extensions, err = intent.DistributionCatalog().Extend(map[string][]string{"welcome": {schema}})
		must(t, err)
	}
	selectSchema(string(raw))
	initial := plan()
	if len(initial.apply) != 4 {
		t.Fatal("missing controller grant")
	}
	role, binding := initial.apply[0].object, initial.apply[1].object
	want := []obj{{"apiGroups": []string{"http.example.org"}, "resources": []string{"httpmessages"}, "verbs": []string{"get", "list", "watch"}}}
	if role.Metadata.Namespace != intent.DefaultWorkloads || !reflect.DeepEqual(role.Fields["rules"], want) ||
		binding.Fields["subjects"].([]obj)[0]["name"] != intent.ApplicationAccount(apps["welcome"]) {
		t.Fatal("controller grant exceeded the approved scope")
	}
	selectSchema(strings.Replace(string(raw), "      schema:", "      subresources: {status: {}}\n      schema:", 1))
	statusRules := append(want, obj{"apiGroups": []string{"http.example.org"}, "resources": []string{"httpmessages/status"}, "verbs": []string{"get", "patch", "update"}})
	if !reflect.DeepEqual(plan().apply[0].object.Fields["rules"], statusRules) {
		t.Fatal("status grant must be limited to the status subresource")
	}
	selectSchema(string(raw))
	for _, a := range initial.apply {
		live[key(a.object)] = serverObject(t, a.object)
	}
	if p := plan(); len(p.apply)+len(p.remove) != 0 {
		t.Fatal("converged grant changed")
	}
	apps["welcome"] = "30384f4d-bd1f-46a9-9b06-128ec2fae63d"
	if p := plan(); len(p.remove) != 1 || len(p.apply) != 1 || p.remove[0].object.Kind != "RoleBinding" {
		t.Fatal("recreated controller inherited access")
	}
	k.extensions = intent.DistributionCatalog()
	k.awaitingPrune = true
	if p := plan(); len(p.remove) != 2 || len(p.apply) != 0 || p.remove[0].object.Metadata.Name != apiControllerPrefix+"welcome" {
		t.Fatal("Flux lost access before it could prune obsolete declarations")
	}
	k.awaitingPrune = false
	if p := plan(); len(p.remove) != 4 || len(p.apply) != 0 {
		t.Fatal("uninstalled application retained access")
	}
}

func TestExtensionDiscoveryAndGrant(t *testing.T) {
	k, f := workloadFixture(t, intent.WorkloadPrefix+intent.DefaultNamespace, "")
	const ns = intent.DefaultWorkloads
	k.config.Applications["web"] = exampleApplication()
	must(t, k.bindScope())
	observe := func(o kubernetes.Object) obj {
		live := serverObject(t, o)
		f.expected[key(o)] = o
		f.live[key(o)] = live
		k.uids[key(o)] = field(live, "metadata", "uid")
		return live
	}
	for _, o := range k.desired() {
		observe(o)
	}
	for _, o := range flux.WorkloadAccess(k.config, intent.WorkloadPrefix+intent.DefaultNamespace, "") {
		observe(o)
	}
	app := kubernetes.Resource(intent.APIVersion("Application"), "Application", ns, "web", obj{"spec": obj{"version": "1.0.0", "package": obj{"name": "example", "registry": "packages"}}})
	app.Metadata.Labels = map[string]string{"kustomize.toolkit.fluxcd.io/name": flux.Binding, "kustomize.toolkit.fluxcd.io/namespace": intent.DefaultSync}
	live := observe(app)
	child(live, "metadata")["generation"] = 1
	uid := field(live, "metadata", "uid")
	out := Result{}
	must(t, k.reconcileExtensions(t.Context(), true, &out))
	if !strings.Contains(out.Pending, "Application/web") || len(out.Proposed) > 0 {
		t.Fatal("missing chart observation allowed grants", out)
	}
	raw, err := os.ReadFile("../../../applications/http/chart/crds/httpmessages.yaml")
	must(t, err)
	var schema obj
	must(t, yaml.Unmarshal(raw, &schema))
	id := field(schema, "metadata", "name")
	crd := kubernetes.Resource("apiextensions.k8s.io/v1", "CustomResourceDefinition", "", id, obj{"spec": schema["spec"]})
	crd.Metadata.Labels = map[string]string{flux.OwnerLabel: catalog.Owner, flux.InstanceLabel: k.config.Cluster.Trust.SystemUID, intent.ApplicationLabel: "web", intent.ApplicationUIDLabel: uid}
	observe(crd)["status"] = obj{"conditions": []any{obj{"type": "Established", "status": "True"}, obj{"type": "NamesAccepted", "status": "True"}}}
	path, _ := k.config.PackagePath(k.config.Applications["web"].Package)
	obs := catalog.Observation{Path: path, UID: uid, Generation: 1, Digest: testPlatform().Digest, Reason: "Ready", Definitions: []string{id}}
	f.live["ConfigMap/"+ns+"/"+catalog.Observations]["data"] = obj{"web": string(encode(t, obs))}
	k.request = func(ctx context.Context, method, path string, body []byte) ([]byte, error) {
		if method == "GET" && strings.HasPrefix(path, "/api/v1/namespaces/"+ns+"/secrets?labelSelector=") {
			return encode(t, obj{"apiVersion": "v1", "kind": "SecretList", "metadata": obj{}, "items": []any{}}), nil
		}
		return f.run(ctx, method, path, body)
	}
	role, binding := extensionGrant([]obj{extensionRule("http.example.org", "httpmessages")})
	for _, o := range flux.Owned(k.config, []kubernetes.Object{role, binding}) {
		f.expected[key(o)] = o
	}
	for _, expected := range []int{2, 0} {
		out = Result{}
		must(t, k.reconcileExtensions(t.Context(), false, &out))
		if out.Pending != "" || len(out.Applied) != expected {
			t.Fatal("unexpected extension grants", out)
		}
	}
	must(t, k.guardBindings(t.Context(), nil))
}
