package delivery

import (
	"encoding/base64"
	"github.com/theking90000/chomage/configuration/intent"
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

func TestPrivateRegistryAndWriter(t *testing.T) {
	k, api := fixture(t, "empty", false, oci)
	k.config.Registry = "packages"
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage", Credential: "pull"}}
	k.config.OperatorImage = "registry.example.org/chomage/images/operator@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	k.clusterWriter = []byte("fixture writer")
	k.registryAuth = []byte(`{"auths":{"registry.example.org":{"auth":"dTpw"}}}`)
	ctx := t.Context()
	desired := k.desired()
	for _, o := range desired {
		api.expected[key(o)] = o
	}
	changes, err := k.inspectAll(ctx, desired)
	must(t, err)
	must(t, k.authorize(false, changes, nil, agree))
	for _, a := range changes {
		must(t, k.apply(ctx, a))
	}
	if field(api.live["Secret/sync/git-writer"], "data", "identity") != base64.StdEncoding.EncodeToString(k.clusterWriter) || field(api.live["GitRepository/sync/chomage"], "spec", "secretRef", "name") != "git-reader" {
		t.Fatal("Git identity separation")
	}
	if field(api.live["HelmRepository/applications/chomage"], "spec", "secretRef", "name") != "chomage-registry" {
		t.Fatal("missing chart credential")
	}
	pod := child(child(child(api.live["Deployment/sync/chomage-operator"], "spec"), "template"), "spec")
	if field(pod["imagePullSecrets"].([]any)[0].(obj), "name") != "chomage-registry" {
		t.Fatal("missing image credential")
	}
	for _, ns := range []string{"sync", "applications"} {
		if field(api.live["Secret/"+ns+"/chomage-registry"], "data", ".dockerconfigjson") != base64.StdEncoding.EncodeToString(k.registryAuth) {
			t.Fatal("registry projection", ns)
		}
	}
	if changes, err = k.inspectAll(ctx, k.desired()); err != nil || len(changes) != 0 {
		t.Fatal("second reconciliation", err)
	}
}

func TestOperatorBootstrap(t *testing.T) {
	k, api := fixture(t, "core", false, oci)
	k.config.OperatorImage = "registry.example.org/chomage/operator@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for _, o := range k.desired() {
		api.expected[key(o)] = o
	}
	ctx := t.Context()
	changes, err := k.inspectAll(ctx, k.desired())
	must(t, err)
	must(t, k.authorize(false, changes, nil, agree))
	for _, a := range changes {
		must(t, k.apply(ctx, a))
	}
	id := "Deployment/sync/chomage-operator"
	deployment := api.live[id]
	if field(deployment, "spec", "template", "spec", "serviceAccountName") != "chomage-operator" {
		t.Fatal("missing dedicated controller identity")
	}
	for _, rule := range api.live["Role/applications/chomage-operator"]["rules"].([]any) {
		for _, resource := range rule.(obj)["resources"].([]any) {
			switch resource {
			case "applications", "applications/status", "helmreleases":
			default:
				t.Fatalf("unexpected controller permission %s", resource)
			}
		}
	}
	if pending, err := k.postconditions(ctx, oid); err != nil || pending == "" {
		t.Fatal("unobserved Deployment was accepted", err)
	}
	child(deployment, "metadata")["generation"] = float64(1)
	deployment["status"] = obj{"observedGeneration": float64(1), "availableReplicas": float64(1), "updatedReplicas": float64(1)}
	if pending, err := k.postconditions(ctx, oid); err != nil || pending != "" {
		t.Fatal("controller failed verification", pending, err)
	}
	if changes, err := k.inspectAll(ctx, k.desired()); err != nil || len(changes) != 0 {
		t.Fatal("controller installation was not idempotent", err)
	}
}
