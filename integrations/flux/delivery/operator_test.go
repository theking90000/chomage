package delivery

import (
	"context"
	"encoding/base64"
	"slices"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/theking90000/chomage/configuration/intent"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
)

func TestOperatorDelegation(t *testing.T) {
	ctx := t.Context()
	k, api := fixture(t, "empty", false)
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	declared := "sha256:" + strings.Repeat("a", 64)
	app := testPlatform()
	app.Digest = declared
	k.config.Applications = map[string]intent.Application{intent.PlatformName: app}
	k.config.Cluster.Operator.SelfUpdate = true
	const id = "OCIRepository/chomage-sync/chomage-platform"
	const grant = "RoleBinding/chomage-sync/" + flux.SelfUpdate
	for _, o := range k.desired() {
		api.expected[key(o)] = o
	}
	checks := 0
	k.request = func(ctx context.Context, method, path string, body []byte) ([]byte, error) {
		if method == "PATCH" && strings.Contains(path, "dryRun=All") {
			if method != "PATCH" || api.live[id] == nil || api.live[grant] != nil || api.live["ValidatingAdmissionPolicyBinding//"+flux.SelfUpdate] == nil {
				t.Fatal("unsafe grant order")
			}
			checks++
			if strings.Contains(string(body), "/spec/interval") {
				return nil, apierrors.NewInvalid(schema.GroupKind{}, "", nil)
			}
			return nil, nil
		}
		data, err := api.run(ctx, method, path, body)
		if method == "POST" && strings.Contains(path, "/namespaces/chomage-sync/kustomizations?") && err == nil && strings.Contains(string(body), `"name":"chomage"`) {
			api.platformChildren(k)
		}
		return data, err
	}
	changes, err := k.inspectAll(ctx, k.desired())
	must(t, err)
	must(t, k.bindScope())
	must(t, k.applyChanges(ctx, changes, nil, &Result{}))
	if checks != 2 || api.live[grant]["subjects"] == nil {
		t.Fatal("missing admission checks or delegation")
	}
	source := api.live[id]
	ref := child(child(source, "spec"), "ref")
	if ref["digest"] != declared {
		t.Fatal("bootstrap ignored platform pin")
	}
	ref["digest"] = "sha256:" + strings.Repeat("c", 64)
	metadata := child(source, "metadata")
	fields := metadata["managedFields"].([]any)
	delete(child(child(fields[0].(obj), "fieldsV1"), "f:spec"), "f:ref")
	metadata["managedFields"] = append(fields, obj{"manager": flux.Operator, "apiVersion": source["apiVersion"], "operation": "Update", "fieldsType": "FieldsV1", "fieldsV1": obj{"f:spec": obj{"f:ref": obj{"f:digest": obj{}}}}})
	if again, e := k.inspectAll(ctx, k.desired()); e != nil || len(again) != 0 {
		t.Fatal("bootstrap fought delegated controller", e)
	}
	if pending, e := k.postconditions(ctx, oid); e != nil || !strings.Contains(pending, "select") {
		t.Fatal("reported stale delegated digest as ready", pending, e)
	}
	k.config.Cluster.Operator.SelfUpdate = false
	for _, o := range k.desired() {
		api.expected[key(o)] = o
	}
	changes, err = k.inspectAll(ctx, k.desired())
	must(t, err)
	if len(changes) != 2 {
		t.Fatalf("expected revoke and restore, got %d changes", len(changes))
	}
	must(t, k.bindScope())
	for _, change := range changes {
		if change.object.Kind == "OCIRepository" {
			before := len(api.writes)
			if err := k.apply(ctx, change); err == nil || len(api.writes) != before {
				t.Fatal("advanced the pin before revocation")
			}
		}
	}
	must(t, k.applyChanges(ctx, changes, nil, &Result{}))
	if api.writes[len(api.writes)-2] != "patch "+grant || api.live[grant]["subjects"] != nil || field(api.live[id], "spec", "ref", "digest") != declared {
		t.Fatal("failed to revoke before reconciling the declared bundle")
	}
	if changes, err = k.inspectAll(ctx, k.desired()); err != nil || len(changes) != 0 {
		t.Fatal("repeated revocation", err)
	}
}

func TestOperatorSecret(t *testing.T) {
	k, api := fixture(t, "complete", false)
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
	if key(obj) != "Secret/chomage-sync/chomage-operator-age" || obj.Fields["immutable"] != true || field(obj.Fields, "data", "identity") != base64.StdEncoding.EncodeToString(k.operatorIdentity) {
		t.Fatal("wrong identity or namespace")
	}
	must(t, k.bindScope())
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
	k, api := fixture(t, "empty", false)
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage", Credential: "pull"}}
	k.config.Applications = map[string]intent.Application{intent.PlatformName: testPlatform()}
	k.clusterWriter = []byte("fixture writer")
	k.registryAuth = map[string][]byte{"pull": []byte(`{"auths":{"registry.example.org":{"auth":"dTpw"}}}`)}
	k.config.Applications["hello"] = intent.Application{Package: intent.Package{Registry: "packages", Name: "charts/hello"}, Version: "1.0.0"}
	ctx := t.Context()
	desired := k.desired()
	for _, o := range desired {
		api.expected[key(o)] = o
	}
	changes, err := k.inspectAll(ctx, desired)
	must(t, err)
	must(t, k.bindScope())
	slices.Reverse(changes) // Input order must not dictate dependency order.
	checks := 0
	k.verifyRevision = func(ctx context.Context) error { checks++; return ctx.Err() }
	var out Result
	must(t, k.applyChanges(ctx, changes, nil, &out))
	if len(out.Applied) != len(changes) || checks == 0 || checks >= len(changes) {
		t.Fatalf("applied %d of %d changes with %d revision checks", len(out.Applied), len(changes), checks)
	}
	syncIndex := slices.Index(api.writes, "create "+kustomization)
	platformIndex := slices.Index(api.writes, "create Kustomization/chomage-sync/chomage-platform")
	sourceIndex := slices.Index(api.writes, "create OCIRepository/chomage-sync/chomage-platform")
	if sourceIndex < 0 || sourceIndex >= platformIndex || platformIndex >= syncIndex {
		t.Fatal("platform delivery order", api.writes)
	}
	if api.live["Secret/chomage-sync/git-writer"] != nil || field(api.live["Secret/chomage-editor/git-reader"], "data", "identity") != base64.StdEncoding.EncodeToString(k.credentials.identity) || field(api.live["Secret/chomage-editor/git-writer"], "data", "identity") != base64.StdEncoding.EncodeToString(k.clusterWriter) || field(api.live["GitRepository/chomage-sync/chomage"], "spec", "secretRef", "name") != "git-reader" {
		t.Fatal("Git identity separation")
	}
	if field(api.live["ConfigMap/chomage-apps/"+intent.RegistryApprovals], "data", "packages.credential") != "pull" {
		t.Fatal("missing chart credential")
	}
	source := api.live["OCIRepository/chomage-sync/chomage-platform"]
	sync := api.live["Kustomization/chomage-sync/chomage-platform"]
	patches := child(sync, "spec")["patches"].([]any)
	if field(source, "spec", "secretRef", "name") != flux.RegistrySecret || len(patches) != 1 ||
		!strings.Contains(field(patches[0].(obj), "patch"), "/spec/chart/spec/secretRef") ||
		!strings.Contains(field(patches[0].(obj), "patch"), "/spec/values/image/pullSecrets") {
		t.Fatal("missing registry credentials for private bundle, charts or image")
	}
	for _, ns := range []string{"chomage-system", "chomage-sync", "chomage-editor", "chomage-updater"} {
		if field(api.live["Secret/"+ns+"/chomage-registry"], "data", ".dockerconfigjson") != base64.StdEncoding.EncodeToString(k.registryAuth["pull"]) {
			t.Fatal("registry projection", ns)
		}
	}
	api.live["ConfigMap/chomage-editor/chomage-editor-tls"]["data"] = obj{"ca.crt": "public certificate"}
	if changes, err = k.inspectAll(ctx, k.desired()); err != nil || len(changes) != 0 {
		t.Fatal("second reconciliation", err)
	}
	const pull = "Secret/chomage-apps/chomage-registry-packages"
	delete(api.live, pull)
	changes, err = k.inspectAll(ctx, k.desired())
	if err != nil || len(changes) != 1 || key(changes[0].object) != pull {
		t.Fatal("expected only the missing pull credential", err)
	}
}

func TestRejectMissingPlatformGrant(t *testing.T) {
	k, api := fixture(t, "complete", false)
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	k.config.Applications = map[string]intent.Application{intent.PlatformName: testPlatform()}
	for _, o := range k.desired() {
		api.expected[key(o)] = o
		api.live[key(o)] = serverObject(t, o)
	}
	api.platformChildren(k)
	for _, id := range []string{"RoleBinding/chomage-apps/chomage-network", "ServiceAccount/chomage-sync/chomage-platform", "ClusterRoleBinding//chomage-crds-install"} {
		live := api.live[id]
		delete(api.live, id)
		if _, err := k.inspectAll(t.Context(), k.desired()); err == nil {
			t.Fatalf("accepted missing grant or identity %s", id)
		}
		api.live[id] = live
	}
	for _, id := range []string{bundleSync, operatorRelease} {
		obj := api.expected[id]
		obj.Metadata.Namespace = intent.DefaultSync
		obj.Metadata.Name = "unapproved"
		api.expected[key(obj)] = obj
		api.live[key(obj)] = serverObject(t, obj)
		if _, err := k.inspectAll(t.Context(), k.desired()); err == nil {
			t.Fatalf("accepted extra %s in sync namespace", obj.Kind)
		}
		delete(api.live, key(obj))
	}
}

func TestOperatorBootstrap(t *testing.T) {
	k, api := fixture(t, "empty", false)
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	k.config.Applications = map[string]intent.Application{intent.PlatformName: testPlatform()}
	for _, o := range k.desired() {
		api.expected[key(o)] = o
	}
	ctx := t.Context()
	changes, err := k.inspectAll(ctx, k.desired())
	must(t, err)
	must(t, k.bindScope())
	must(t, k.applyChanges(ctx, changes, nil, &Result{}))
	const sourceID = "OCIRepository/chomage-sync/chomage-platform"
	const syncID = "Kustomization/chomage-sync/chomage-platform"
	source, sync := api.live[sourceID], api.live[syncID]
	for _, o := range k.desired() {
		if o.Kind == "HelmRelease" || o.Kind == "OCIRepository" && key(o) != sourceID {
			t.Fatal("bootstrap owns a Flux child")
		}
	}
	schema := child(api.live[schemaSync], "spec")
	if schema["serviceAccountName"] != flux.CRDInstaller || schema["path"] != "./crds" || schema["prune"] != false || schema["wait"] != true || field(schema, "sourceRef", "name") != intent.PlatformSource {
		t.Fatal("missing dedicated, non-pruning CRD sync")
	}
	for _, syncID := range []string{bundleSync, kustomization} {
		deps, _ := child(api.live[syncID], "spec")["dependsOn"].([]any)
		if len(deps) != 1 || field(deps[0].(obj), "name") != intent.CRDSource {
			t.Fatalf("%s must wait on schemas", syncID)
		}
	}
	if field(sync, "spec", "path") != "./components" || field(sync, "spec", "serviceAccountName") != intent.PlatformSource || field(sync, "spec", "sourceRef", "name") != intent.PlatformSource ||
		child(sync, "spec")["wait"] != true || child(sync, "spec")["prune"] != true || child(sync, "spec")["patches"] != nil ||
		field(source, "spec", "ref", "digest") != testPlatform().Digest || field(source, "spec", "url") != "oci://registry.example.org/chomage/releases/chomage" {
		t.Fatal("missing isolated platform source or sync")
	}
	api.platformChildren(k)
	if pending, e := k.postconditions(ctx, oid); e != nil || pending != "" {
		t.Fatal(pending, e)
	}
	child(sync, "status")["lastAppliedRevision"] = "older"
	if pending, e := k.postconditions(ctx, oid); e != nil || !strings.Contains(pending, platformSync) {
		t.Fatal("accepted old revision", pending, e)
	}
	child(sync, "status")["lastAppliedRevision"] = testPlatform().Digest
	ref := child(child(source, "spec"), "ref")
	ref["digest"] = "sha256:" + strings.Repeat("a", 64)
	pin, err := compareObject(k.config, api.expected[sourceID], source)
	if err != nil || pin == nil || len(pin.patch) != 3 || pin.patch[2]["path"] != "/spec/ref/digest" || pin.patch[2]["value"] != testPlatform().Digest {
		t.Fatal("unprotected source patch", err)
	}
	child(source, "spec")["url"] = "oci://another/repo"
	if _, err = compareObject(k.config, api.expected[sourceID], source); err == nil {
		t.Fatal("authorized another source")
	}
}

func TestChartRegistryIsolation(t *testing.T) {
	k, _ := fixture(t, "empty", false)
	k.config.Registries = map[string]intent.Registry{
		"first":  {Repository: "registry.example.org/first", Credential: "alpha"},
		"second": {Repository: "registry.example.org/second", Credential: "beta"},
		"public": {Repository: "registry.example.org"},
		"unused": {Repository: "registry.example.org/unused", Credential: "other"},
	}
	k.registryAuth = map[string][]byte{"alpha": []byte("first login"), "beta": []byte("second login"), "other": []byte("future login")}
	for app, registry := range map[string]string{"one": "first", "two": "second", "another": "first", "three": "public"} {
		k.config.Applications[app] = intent.Application{Package: intent.Package{Registry: registry, Name: "charts/http"}, Version: "1.0.0"}
	}
	must(t, k.bindScope())
	sources, credentials := 0, 0
	for _, o := range k.desired() {
		name := o.Metadata.Name
		switch o.Kind {
		case "ConfigMap":
			if name != intent.RegistryApprovals {
				continue
			}
			for n, r := range k.config.Registries {
				sources++
				if field(o.Fields, "data", n) != r.Repository || child(o.Fields, "data")[n+".credential"] != r.Credential {
					t.Fatal("incorrect registry approval", n)
				}
			}
		case "Secret":
			if o.Metadata.Namespace != intent.DefaultWorkloads {
				continue
			}
			credentials++
			registry := k.config.Registries[strings.TrimPrefix(name, flux.RegistrySecret+"-")]
			login := k.registryAuth[registry.Credential]
			if len(login) == 0 || field(o.Fields, "data", ".dockerconfigjson") != base64.StdEncoding.EncodeToString(login) {
				t.Fatal("registry credential crossed a source boundary")
			}
		}
	}
	if sources != 4 || credentials != 3 {
		t.Fatalf("got %d sources and %d credentials", sources, credentials)
	}
	k.config.Registries["first"] = k.config.Registries["second"]
	if k.checkScope() == nil {
		t.Fatal("changed registry inherited the approval for a different source")
	}
}

func TestRegistryWithdrawal(t *testing.T) {
	k, _ := fixture(t, "empty", false)
	c := &k.config
	c.Registries = map[string]intent.Registry{
		"packages": {Repository: "registry.example.org/chomage"},
		"former":   {Repository: "registry.example.org/team", Credential: "login"},
	}
	c.Applications = map[string]intent.Application{intent.PlatformName: testPlatform()}
	ns := intent.DefaultWorkloads
	k.uids = map[string]string{"Namespace//" + ns: "present"}
	objects := map[string]obj{}
	for _, o := range k.desired() {
		if o.Metadata.Namespace == ns && (o.Metadata.Name == intent.RegistryApprovals || o.Metadata.Name == intent.ChartSecret("former") || o.Kind == "Role" && o.Metadata.Name == flux.Updater) {
			objects[o.Kind] = serverObject(t, o)
		}
	}
	delete(c.Registries, "former")
	for _, o := range k.desired() {
		if o.Metadata.Name == intent.RegistryApprovals {
			change, err := compareObject(*c, o, objects["ConfigMap"])
			if err != nil || change == nil || change.patch[2]["path"] != "/data" {
				t.Fatal("failed to withdraw registry approval", err)
			}
			child(objects["ConfigMap"], "data")["packages"] = "other.example.org/team"
			if _, err := compareObject(*c, o, objects["ConfigMap"]); err == nil {
				t.Fatal("redirected an approved registry")
			}
		}
		if o.Metadata.Namespace == ns && o.Metadata.Name == flux.Updater && o.Kind == "Role" {
			change, err := compareObject(*c, o, objects["Role"])
			if err != nil || change == nil || change.patch[2]["path"] != "/rules" {
				t.Fatal("failed to withdraw named secret access", err)
			}
		}
	}
	k.request = func(_ context.Context, method, path string, _ []byte) ([]byte, error) {
		if method != "GET" || !strings.Contains(path, "?labelSelector=") {
			t.Fatal("unexpected inventory", method, path)
		}
		kind := "Secret"
		return encode(t, obj{"kind": kind + "List", "apiVersion": objects[kind]["apiVersion"], "metadata": obj{}, "items": []any{objects[kind]}}), nil
	}
	actions, err := k.retiredRegistries(t.Context())
	if err != nil || len(actions) != 1 || actions[0].object.Kind != "Secret" {
		t.Fatal("did not remove obsolete login", err)
	}
	delete(child(child(objects["Secret"], "metadata"), "labels"), flux.OwnerLabel)
	if _, err := k.retiredRegistries(t.Context()); err == nil {
		t.Fatal("would remove a foreign credential")
	}
}

func TestControllerSplit(t *testing.T) {
	ctx := t.Context()
	k, f := fixture(t, "complete", false)
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	k.config.Applications = map[string]intent.Application{intent.PlatformName: testPlatform()}
	for _, o := range k.desired() {
		id := key(o)
		f.expected[id] = o
		if o.Metadata.Name == flux.PermissionController {
			delete(f.live, id)
			continue
		}
		switch id {
		case "Role/chomage-apps/" + flux.Operator, "Role/chomage-sync/" + flux.OperatorSync, "Role/chomage-system/" + intent.PlatformSource:
			o, _ = flux.PreviousAPIScope(k.config, o)
		}
		f.live[id] = serverObject(t, o)
	}
	f.platformChildren(k)
	delete(f.live, "HelmRelease/chomage-system/"+flux.PermissionController)
	delete(f.live, "HelmRelease/chomage-system/"+flux.NetworkController)
	f.releases = []any{obj{"metadata": obj{"name": "existing"}}}
	must(t, k.bindScope())
	f.pods = []any{obj{"spec": obj{"serviceAccountName": flux.PermissionController}}}
	if _, err := k.inspectAll(ctx, k.desired()); err == nil || !strings.Contains(err.Error(), "pod use") {
		t.Fatal("accepted a pod using the new identity", err)
	}
	f.pods = nil
	changes, err := k.inspectAll(ctx, k.desired())
	must(t, err)
	if len(changes) != 8 {
		t.Fatalf("expected five creates and three scoped Role changes, got %d", len(changes))
	}
	groups, err := deliveryGroups(changes)
	must(t, err)
	for _, group := range groups {
		if group[0].expandsControllers() {
			break
		}
		must(t, k.applyGroup(ctx, group))
	}
	// Restart after creating the new bindings, before authorizing the releases.
	changes, err = k.inspectAll(ctx, k.desired())
	must(t, err)
	if len(changes) != 1 || !changes[0].expandsControllers() {
		t.Fatalf("unexpected remaining changes: %d", len(changes))
	}
	must(t, k.applyChanges(ctx, changes, nil, &Result{}))
	if again, err := k.inspectAll(ctx, k.desired()); err != nil || len(again) != 0 {
		t.Fatal("split did not converge", err)
	}
	delete(f.live, "RoleBinding/chomage-sync/"+flux.PermissionController)
	if _, err := k.inspectAll(ctx, k.desired()); err == nil {
		t.Fatal("restored a missing grant after the split")
	}
}
