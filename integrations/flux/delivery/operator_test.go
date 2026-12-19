package delivery

import (
	"encoding/base64"
	"testing"
)

func TestOperatorSecret(t *testing.T) {
	k, api := fixture(t, "complete", false, "")
	k.operatorIdentity = []byte("synthetic operator identity")
	desired := k.desired()
	for _, obj := range desired {
		api.expected[key(obj)] = obj
	}
	changes, err := k.inspectAll(t.Context(), desired)
	must(t, err)
	if len(changes) != 1 || !changes[0].create {
		t.Fatal("expected one new operator secret")
	}
	obj := changes[0].object
	if key(obj) != "Secret/sync/chomage-operator-age" || obj.Fields["immutable"] != true || field(obj.Fields, "data", "identity") != base64.StdEncoding.EncodeToString(k.operatorIdentity) {
		t.Fatal("wrong identity or namespace")
	}
	must(t, k.authorize(false, changes, []string{changes[0].description()}, agree))
	must(t, k.apply(t.Context(), changes[0]))
	live := api.live[key(obj)]
	if action, err := inspect(obj, live); err != nil || action != nil {
		t.Fatal("identical secret requires a write", err)
	}
	child(live, "data")["identity"] = "unrelated"
	if _, err = inspect(obj, live); err == nil {
		t.Fatal("replaced a different identity")
	}
}
