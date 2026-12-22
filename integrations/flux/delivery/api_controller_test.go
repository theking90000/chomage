package delivery

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

func TestAPIControllerGrant(t *testing.T) {
	raw, err := os.ReadFile("../../../applications/http/chart/crds/httpmessages.yaml")
	must(t, err)
	c := demo(t)
	c.Applications["welcome"] = intent.Application{Namespace: intent.IsolatedNamespace}
	api := intent.ApplicationAPI{Definitions: []string{string(raw)}}
	c.ApplicationAPIs = map[string]intent.ApplicationAPI{"welcome": api}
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
		t.Fatal("import implicitly granted controller access")
	}
	api.Controller = true
	c.ApplicationAPIs["welcome"] = api
	initial := plan()
	if len(initial.apply) != 2 {
		t.Fatal("missing controller grant")
	}
	role, binding := initial.apply[0].object, initial.apply[1].object
	want := []obj{{"apiGroups": []string{"http.example.org"}, "resources": []string{"httpmessages"}, "verbs": []string{"get", "list", "watch"}}}
	if role.Metadata.Namespace != intent.DefaultWorkloads || !reflect.DeepEqual(role.Fields["rules"], want) ||
		binding.Fields["subjects"].([]obj)[0]["name"] != intent.ApplicationAccount(apps["welcome"]) {
		t.Fatal("controller grant exceeded the approved scope")
	}
	withStatus := api
	withStatus.Definitions = []string{strings.Replace(string(raw), "      schema:", "      subresources: {status: {}}\n      schema:", 1)}
	c.ApplicationAPIs["welcome"] = withStatus
	statusRules := append(want, obj{"apiGroups": []string{"http.example.org"}, "resources": []string{"httpmessages/status"}, "verbs": []string{"get", "patch", "update"}})
	if !reflect.DeepEqual(plan().apply[0].object.Fields["rules"], statusRules) {
		t.Fatal("status grant must be limited to the status subresource")
	}
	c.ApplicationAPIs["welcome"] = api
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
	delete(c.ApplicationAPIs, "welcome")
	if p := plan(); len(p.remove) != 2 || len(p.apply) != 0 {
		t.Fatal("uninstalled application retained access")
	}
}
