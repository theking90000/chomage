package delivery

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
)

func TestAccessVerification(t *testing.T) {
	k, f := fixture(t, "complete", false)
	ctx := t.Context()
	const name = "alice"
	k.config.KubernetesAccess = map[string]coreapi.KubernetesAccess{name: {ClusterRole: "view"}}
	must(t, k.bindScope())
	k.uids = map[string]string{"Namespace//" + coreapi.DefaultWorkloads: "present"}
	o := accessDeclaration(k.config, name)
	o.Metadata.Labels = map[string]string{"kustomize.toolkit.fluxcd.io/name": flux.Binding, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultSync}
	live := serverObject(t, o)
	child(live, "metadata")["generation"] = float64(2)
	f.live[key(o)], f.expected[key(o)] = live, o
	p, err := k.accessChanges(ctx)
	must(t, err)
	if len(p.apply) != 1 || len(f.writes) != 0 {
		t.Fatal("expected a single proposed binding")
	}
	binding := p.apply[0].object
	f.live[key(binding)] = serverObject(t, binding)
	writes := 0
	k.request = func(ctx context.Context, method, path string, body []byte) ([]byte, error) {
		if method == "GET" {
			return f.run(ctx, method, path, body)
		}
		writes++
		var ops []obj
		must(t, json.Unmarshal(body, &ops))
		if method != "PATCH" || path != collection(o)+"/"+name+"/status?fieldManager="+manager+"&fieldValidation=Strict" ||
			len(ops) != 4 || !reflect.DeepEqual(ops[:2], conditional(o, live).patch) ||
			!reflect.DeepEqual(ops[2], obj{"op": "test", "path": "/metadata/generation", "value": float64(2)}) ||
			ops[3]["op"] != "add" || ops[3]["path"] != "/status" {
			t.Fatal("unexpected status write", method, path)
		}
		live["status"] = ops[3]["value"]
		child(live, "metadata")["resourceVersion"] = "101"
		return encode(t, live), nil
	}
	must(t, k.recordAccessStatus(ctx))
	must(t, k.recordAccessStatus(ctx))
	status := child(live, "status")
	c := status["conditions"].([]any)[0].(obj)
	if writes != 1 || status["observedGeneration"] != float64(2) || c["observedGeneration"] != float64(2) ||
		c["type"] != "Verified" || c["status"] != "True" || c["reason"] != "GrantsVerified" {
		t.Fatal("expected one verified generation", writes, status)
	}
	delete(f.live, key(binding))
	if err := k.recordAccessStatus(ctx); err == nil || writes != 1 {
		t.Fatal("trusted recorded verification after grant drift")
	}
}
