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
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestOperatorDelegation(t *testing.T) {
	ctx := t.Context()
	k, api := fixture(t, "empty", oci)
	k.config.Registry = "packages"
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	declared := "sha256:" + strings.Repeat("a", 64)
	app := testPlatform()
	app.Digest = declared
	k.config.Applications = map[string]intent.Application{intent.PlatformName: app}
	k.config.Cluster.Operator.SelfUpdate = true
	const id = "OCIRepository/chomage-system/chomage-platform"
	const grant = "RoleBinding/chomage-system/" + flux.SelfUpdate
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
		if method == "POST" && strings.Contains(path, "/namespaces/sync/kustomizations?") && err == nil {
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
	k, api := fixture(t, "complete", "")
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
	k, api := fixture(t, "empty", oci)
	k.config.Registry = "packages"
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
	platformIndex := slices.Index(api.writes, "create Kustomization/chomage-system/chomage-platform")
	sourceIndex := slices.Index(api.writes, "create OCIRepository/chomage-system/chomage-platform")
	if sourceIndex < 0 || sourceIndex >= platformIndex || platformIndex >= syncIndex {
		t.Fatal("platform delivery order", api.writes)
	}
	if api.live["Secret/sync/git-writer"] != nil || field(api.live["Secret/chomage-editor/git-reader"], "data", "identity") != base64.StdEncoding.EncodeToString(k.credentials.identity) || field(api.live["Secret/chomage-editor/git-writer"], "data", "identity") != base64.StdEncoding.EncodeToString(k.clusterWriter) || field(api.live["GitRepository/sync/chomage"], "spec", "secretRef", "name") != "git-reader" {
		t.Fatal("Git identity separation")
	}
	if field(api.live["HelmRepository/applications/packages"], "spec", "secretRef", "name") != "chomage-registry-packages" {
		t.Fatal("missing chart credential")
	}
	source := api.live["OCIRepository/chomage-system/chomage-platform"]
	sync := api.live["Kustomization/chomage-system/chomage-platform"]
	if field(source, "spec", "secretRef", "name") != flux.RegistrySecret || len(child(sync, "spec")["patches"].([]any)) != 2 {
		t.Fatal("missing registry credentials for private bundle, charts or image")
	}
	for _, ns := range []string{"chomage-system", "chomage-crds", "chomage-editor"} {
		if field(api.live["Secret/"+ns+"/chomage-registry"], "data", ".dockerconfigjson") != base64.StdEncoding.EncodeToString(k.registryAuth["pull"]) {
			t.Fatal("registry projection", ns)
		}
	}
	api.live["ConfigMap/chomage-editor/chomage-editor-tls"]["data"] = obj{"ca.crt": "public certificate"}
	if changes, err = k.inspectAll(ctx, k.desired()); err != nil || len(changes) != 0 {
		t.Fatal("second reconciliation", err)
	}
	const pull = "Secret/applications/chomage-registry-packages"
	delete(api.live, pull)
	changes, err = k.inspectAll(ctx, k.desired())
	if err != nil || len(changes) != 1 || key(changes[0].object) != pull {
		t.Fatal("expected only the missing pull credential", err)
	}
}

func TestNewControllerInExistingRelease(t *testing.T) {
	k, api := fixture(t, "complete", oci)
	k.config.Registry = "packages"
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	k.config.Applications = map[string]intent.Application{intent.PlatformName: testPlatform()}
	for _, o := range k.desired() {
		api.expected[key(o)] = o
		if o.Metadata.Name != flux.NetworkController {
			api.live[key(o)] = serverObject(t, o)
		}
	}
	deployment := kubernetes.Resource("apps/v1", "Deployment", intent.OperatorNamespace, flux.Operator+"-network", nil)
	api.expected[key(deployment)] = deployment
	api.live[key(deployment)] = serverObject(t, deployment)
	if _, err := k.inspectAll(t.Context(), k.desired()); err == nil {
		t.Fatal("granted an existing workload missing permissions")
	}
	delete(api.live, key(deployment))
	changes, err := k.inspectAll(t.Context(), k.desired())
	must(t, err)
	if len(changes) != 3 {
		t.Fatal("expected only network account, role and binding", len(changes))
	}
	must(t, k.bindScope())
	must(t, k.applyChanges(t.Context(), changes, nil, &Result{}))
}

func TestOperatorBootstrap(t *testing.T) {
	k, api := fixture(t, "core", oci)
	k.config.Registry = "packages"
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
	const sourceID = "OCIRepository/chomage-system/chomage-platform"
	const syncID = "Kustomization/chomage-system/chomage-platform"
	source, sync := api.live[sourceID], api.live[syncID]
	for _, o := range k.desired() {
		if o.Kind == "HelmRelease" || o.Kind == "OCIRepository" && key(o) != sourceID {
			t.Fatal("bootstrap owns a Flux child")
		}
	}
	if field(sync, "spec", "serviceAccountName") != intent.PlatformSource || field(sync, "spec", "sourceRef", "name") != intent.PlatformSource ||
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

func TestControllerObservationUpgrade(t *testing.T) {
	k, api := fixture(t, "complete", oci)
	k.config.Registry = "packages"
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	k.config.Applications = map[string]intent.Application{intent.PlatformName: testPlatform()}
	for _, o := range k.desired() {
		api.expected[key(o)] = o
		if o.Metadata.Name != flux.OperatorSync {
			api.live[key(o)] = serverObject(t, o)
		}
	}
	for name, resources := range map[string][]any{flux.Operator: {"applications", "clusters", "machines"}, flux.NetworkController: {"networks", "networkmembers", "machines", "keys"}} {
		rule := api.live["Role/applications/"+name]["rules"].([]any)[0].(obj)
		rule["resources"] = resources
		verbs := rule["verbs"]
		rule["verbs"] = []any{"*"}
		if _, err := k.inspectAll(t.Context(), k.desired()); err == nil {
			t.Fatal("accepted additional permissions")
		}
		rule["verbs"] = verbs
	}
	api.releases = []any{obj{}} // Unrelated workloads are already running.
	changes, err := k.inspectAll(t.Context(), k.desired())
	must(t, err)
	if len(changes) != 4 {
		t.Fatal("expected scoped controller reads", len(changes))
	}
	must(t, k.bindScope())
	must(t, k.applyChanges(t.Context(), changes, nil, &Result{}))
	if changes, err = k.inspectAll(t.Context(), k.desired()); err != nil || len(changes) != 0 {
		t.Fatal("unstable observer permissions", err)
	}
}

func TestChartRegistryIsolation(t *testing.T) {
	k, _ := fixture(t, "empty", oci)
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
		case "HelmRepository":
			sources++
			r := k.config.Registries[name]
			var secret string
			if r.Credential != "" {
				secret = intent.ChartSecret(name)
			}
			if field(o.Fields, "spec", "url") != "oci://"+r.Repository || field(o.Fields, "spec", "secretRef", "name") != secret {
				t.Fatal("incorrect chart source for", name)
			}
		case "Secret":
			if o.Metadata.Namespace != k.config.GitOps.WorkloadNamespace {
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
	k, _ := fixture(t, "empty", oci)
	c := &k.config
	c.Registry = "packages"
	c.Registries = map[string]intent.Registry{
		"packages": {Repository: "registry.example.org/chomage"},
		"former":   {Repository: "registry.example.org/team", Credential: "login"},
	}
	c.Applications = map[string]intent.Application{intent.PlatformName: testPlatform()}
	ns := c.GitOps.WorkloadNamespace
	k.uids = map[string]string{"Namespace//" + ns: "present"}
	objects := map[string]obj{}
	for _, o := range k.desired() {
		if o.Metadata.Namespace == ns && (o.Metadata.Name == "former" || o.Metadata.Name == intent.ChartSecret("former") || o.Kind == "Role" && o.Metadata.Name == intent.Provisioner) {
			objects[o.Kind] = serverObject(t, o)
		}
	}
	delete(c.Registries, "former")
	for _, o := range k.desired() {
		if o.Metadata.Name == intent.Provisioner && o.Kind == "Role" {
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
		kind := "HelmRepository"
		if strings.Contains(path, "/secrets?") {
			kind = "Secret"
		}
		return encode(t, obj{"kind": kind + "List", "apiVersion": objects[kind]["apiVersion"], "metadata": obj{}, "items": []any{objects[kind]}}), nil
	}
	actions, err := k.retiredRegistries(t.Context())
	if err != nil || len(actions) != 2 || actions[0].object.Kind != "Secret" || actions[1].object.Kind != "HelmRepository" {
		t.Fatal("did not withdraw both projections", err)
	}
	delete(child(child(objects["Secret"], "metadata"), "labels"), flux.OwnerLabel)
	if _, err := k.retiredRegistries(t.Context()); err == nil {
		t.Fatal("would remove a foreign credential")
	}
}
