package delivery

import (
	"context"
	"encoding/base64"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/theking90000/chomage/applications/flux"
	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestOperatorDelegation(t *testing.T) {
	ctx := t.Context()
	k, api := fixture(t, "empty", false, oci)
	k.config.Registry = "packages"
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	declared := "sha256:" + strings.Repeat("a", 64)
	app := intent.DefaultPlatform()
	app.Values = obj{"image": obj{"digest": declared}}
	k.config.Applications = map[string]intent.Application{intent.PlatformName: app}
	k.config.Cluster.Operator.SelfUpdate = true
	const id = "HelmRelease/chomage-system/chomage-operator"
	const grant = "RoleBinding/chomage-system/" + flux.SelfUpdate
	for _, o := range k.desired() {
		api.expected[key(o)] = o
	}
	checks := 0
	k.request = func(ctx context.Context, method, path string, body []byte) ([]byte, error) {
		if strings.Contains(path, "dryRun=All") {
			if method != "PATCH" || api.live[id] == nil || api.live[grant] != nil || api.live["ValidatingAdmissionPolicyBinding//"+flux.SelfUpdate] == nil {
				t.Fatal("unsafe grant order")
			}
			checks++
			if strings.Contains(string(body), "/spec/interval") {
				return nil, apierrors.NewInvalid(schema.GroupKind{}, "", nil)
			}
			return nil, nil
		}
		return api.run(ctx, method, path, body)
	}
	changes, err := k.inspectAll(ctx, k.desired())
	must(t, err)
	must(t, k.authorize(false, changes, nil, agree))
	must(t, k.applyChanges(ctx, changes, nil, &Result{}))
	if checks != 2 || api.live[grant]["subjects"] == nil {
		t.Fatal("missing admission checks or delegation")
	}
	hr := api.live[id]
	image := child(child(child(hr, "spec"), "values"), "image")
	if image["digest"] != declared {
		t.Fatal("initial release ignored the declared digest")
	}
	image["digest"] = "sha256:" + strings.Repeat("b", 64)
	m := child(hr, "metadata")
	m["managedFields"] = append(m["managedFields"].([]any), obj{"manager": flux.Operator, "apiVersion": hr["apiVersion"], "operation": "Update", "fieldsType": "FieldsV1", "fieldsV1": obj{"f:spec": obj{"f:values": obj{"f:image": obj{"f:digest": obj{}}}}}})
	image["repository"] = "another"
	if _, err = k.inspectAll(ctx, k.desired()); err == nil {
		t.Fatal("accepted changed repository")
	}
	image["repository"] = "registry.example.org/chomage/images/operator"
	changes, err = k.inspectAll(ctx, k.desired())
	must(t, err)
	want := append(conditional(api.expected[id], hr).patch, obj{"op": "replace", "path": "/spec/values/image/digest", "value": declared})
	if len(changes) != 1 || key(changes[0].object) != id || !reflect.DeepEqual(changes[0].patch, want) {
		t.Fatal("expected a conditional digest-only repair with self-update enabled")
	}
	// The source has fetched the new revision but the Application still
	// belongs to the preceding Kustomization. No release write is safe.
	status := child(api.live[kustomization], "status")
	status["lastAppliedRevision"] = "old"
	writes := len(api.writes)
	request := k.request
	stale, cancel := context.WithCancel(ctx)
	defer cancel()
	k.request = func(ctx context.Context, method, path string, body []byte) ([]byte, error) {
		data, e := request(ctx, method, path, body)
		if strings.Contains(path, "/kustomizations/") {
			cancel()
		}
		return data, e
	}
	if e := k.applyChanges(stale, changes, nil, &Result{}); !errors.Is(e, context.Canceled) || len(api.writes) != writes {
		t.Fatal("did not wait for Flux before patching the operator", e)
	}
	k.request = request
	status["lastAppliedRevision"] = revision
	// An intervening Helm status update advances the resource version.
	m["resourceVersion"] = "472"
	must(t, k.applyChanges(ctx, changes, nil, &Result{}))
	// A second reconciler with the same plan must observe the completed
	// update and leave the release alone.
	must(t, k.applyChanges(ctx, changes, nil, &Result{}))
	if len(api.writes) != writes+1 {
		t.Fatal("duplicate operator update")
	}
	if again, err := k.inspectAll(ctx, k.desired()); err != nil || len(again) != 0 {
		t.Fatal("repeated image update", err)
	}
	child(child(child(api.live[id], "spec"), "values"), "image")["digest"] = "sha256:" + strings.Repeat("c", 64)
	k.config.Cluster.Operator.SelfUpdate = false
	for _, o := range k.desired() {
		api.expected[key(o)] = o
	}
	changes, err = k.inspectAll(ctx, k.desired())
	must(t, err)
	if len(changes) != 2 {
		t.Fatalf("expected revoke and restore, got %d changes", len(changes))
	}
	must(t, k.applyChanges(ctx, changes, nil, &Result{}))
	if api.writes[len(api.writes)-2] != "patch "+grant || api.live[grant]["subjects"] != nil || field(api.live[id], "spec", "values", "image", "digest") != declared {
		t.Fatal("failed to revoke before reconciling the declared image")
	}
	if changes, err = k.inspectAll(ctx, k.desired()); err != nil || len(changes) != 0 {
		t.Fatal("repeated revocation", err)
	}
}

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
	k.config.Applications = map[string]intent.Application{intent.PlatformName: intent.DefaultPlatform()}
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
	slices.Reverse(changes) // Input order must not dictate dependency order.
	checks := 0
	k.verifyRevision = func(ctx context.Context) error { checks++; return ctx.Err() }
	var out Result
	must(t, k.applyChanges(ctx, changes, nil, &out))
	if len(out.Applied) != len(changes) || checks == 0 || checks >= len(changes) {
		t.Fatalf("applied %d of %d changes with %d revision checks", len(out.Applied), len(changes), checks)
	}
	syncIndex := slices.Index(api.writes, "create "+kustomization)
	schemaIndex := slices.Index(api.writes, "create HelmRelease/chomage-crds/chomage-crds")
	if schemaIndex < 0 || schemaIndex >= syncIndex {
		t.Fatal("schema release must precede Git sync", api.writes)
	}
	chartIndex := slices.Index(api.writes, "create OCIRepository/chomage-system/chomage-operator")
	if !strings.HasPrefix(api.writes[0], "create Namespace/") || !strings.HasPrefix(api.writes[len(api.writes)-1], "create HelmRelease/") || syncIndex < 0 || syncIndex >= chartIndex {
		t.Fatal("dependency order", api.writes)
	}
	if field(api.live["Secret/sync/git-writer"], "data", "identity") != base64.StdEncoding.EncodeToString(k.clusterWriter) || field(api.live["GitRepository/sync/chomage"], "spec", "secretRef", "name") != "git-reader" {
		t.Fatal("Git identity separation")
	}
	if field(api.live["HelmRepository/applications/chomage"], "spec", "secretRef", "name") != "chomage-registry" {
		t.Fatal("missing chart credential")
	}
	crdSource := api.live["OCIRepository/chomage-crds/chomage-crds"]
	if field(crdSource, "spec", "ref", "digest") != intent.CRDChartDigest || field(crdSource, "spec", "secretRef", "name") != flux.RegistrySecret {
		t.Fatal("missing private schema chart pin or pull credential")
	}
	schema := api.live["HelmRelease/chomage-crds/chomage-crds"]
	if field(schema, "spec", "serviceAccountName") != flux.CRDInstaller || field(schema, "spec", "install", "crds") != "CreateReplace" || field(schema, "spec", "upgrade", "crds") != "CreateReplace" {
		t.Fatal("unsafe CRD release")
	}
	status := child(schema, "status")
	status["lastAttemptedRevisionDigest"] = intent.OperatorChartDigest
	if pending, e := k.postconditions(ctx, oid); e != nil || pending != crdPending {
		t.Fatal("stale CRD release must block readiness", pending, e)
	}
	status["lastAttemptedRevisionDigest"] = intent.CRDChartDigest
	source := api.live["OCIRepository/chomage-system/chomage-operator"]
	if field(source, "spec", "secretRef", "name") != "chomage-registry" {
		t.Fatal("missing private operator chart credential")
	}
	release := api.live["HelmRelease/chomage-system/chomage-operator"]
	deps := child(release, "spec")["dependsOn"]
	if !reflect.DeepEqual(deps, []any{obj{"name": flux.CRDs, "namespace": flux.CRDs}}) ||
		field(release, "metadata", "annotations", intent.PlatformVersionAnnotation) != intent.PlatformVersion ||
		field(release, "metadata", "annotations", intent.OperatorImageAnnotation) != intent.OperatorImageDigest ||
		field(release, "spec", "serviceAccountName") != flux.OperatorInstaller ||
		field(source, "spec", "url") != oci+"/operator" || field(crdSource, "spec", "url") != oci+"/chomage-crds" {
		t.Fatal("expected separate chart sources, installers and a dependency on the CRDs")
	}
	const releaseID = "HelmRelease/chomage-system/chomage-operator"
	previous := serverObject(t, api.expected[releaseID])
	delete(child(previous, "metadata"), "annotations")
	delete(child(previous, "spec"), "dependsOn")
	change, err := k.inspect(api.expected[releaseID], previous)
	if err != nil || change == nil || len(change.patch) != 4 {
		t.Fatal("expected guarded dependency and defaults patch", err)
	}
	child(previous, "spec")["dependsOn"] = []any{obj{"name": "unrelated"}}
	if _, err = k.inspect(api.expected[releaseID], previous); err == nil {
		t.Fatal("accepted a foreign dependency")
	}
	pulls := child(child(child(release, "spec"), "values"), "image")["pullSecrets"].([]any)
	if len(pulls) != 1 || pulls[0] != "chomage-registry" {
		t.Fatal("missing private operator image credential")
	}
	for _, ns := range []string{"chomage-system", "applications", "chomage-crds"} {
		if field(api.live["Secret/"+ns+"/chomage-registry"], "data", ".dockerconfigjson") != base64.StdEncoding.EncodeToString(k.registryAuth) {
			t.Fatal("registry projection", ns)
		}
	}
	if changes, err = k.inspectAll(ctx, k.desired()); err != nil || len(changes) != 0 {
		t.Fatal("second reconciliation", err)
	}
	const pull = "Secret/applications/chomage-registry"
	delete(api.live, pull)
	changes, err = k.inspectAll(ctx, k.desired())
	if err != nil || len(changes) != 1 || key(changes[0].object) != pull {
		t.Fatal("expected only the missing pull credential", err)
	}
}

func TestNewControllerInExistingRelease(t *testing.T) {
	k, api := fixture(t, "complete", false, oci)
	k.config.Registry = "packages"
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	k.config.Applications = map[string]intent.Application{intent.PlatformName: intent.DefaultPlatform()}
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
	must(t, k.authorize(false, changes, nil, agree))
	must(t, k.applyChanges(t.Context(), changes, nil, &Result{}))
}

func TestOperatorBootstrap(t *testing.T) {
	k, api := fixture(t, "core", false, oci)
	k.config.Registry = "packages"
	k.config.Registries = map[string]intent.Registry{"packages": {Repository: "registry.example.org/chomage"}}
	k.config.Applications = map[string]intent.Application{intent.PlatformName: intent.DefaultPlatform()}
	for _, o := range k.desired() {
		api.expected[key(o)] = o
	}
	ctx := t.Context()
	changes, err := k.inspectAll(ctx, k.desired())
	must(t, err)
	must(t, k.authorize(false, changes, nil, agree))
	must(t, k.applyChanges(ctx, changes, nil, &Result{}))
	id := "HelmRelease/chomage-system/chomage-operator"
	release := api.live[id]
	if field(release, "spec", "serviceAccountName") != "chomage-operator-install" || field(release, "spec", "values", "workloadNamespace") != "applications" ||
		field(release, "spec", "chartRef", "kind") != "OCIRepository" || field(api.live["OCIRepository/chomage-system/chomage-operator"], "spec", "ref", "digest") != intent.OperatorChartDigest {
		t.Fatal("missing isolated bootstrap release")
	}
	const sourceID = "OCIRepository/chomage-system/chomage-operator"
	source := api.live[sourceID]
	ref := child(child(source, "spec"), "ref")
	ref["digest"] = "sha256:" + strings.Repeat("a", 64)
	pin, err := k.inspect(api.expected[sourceID], source)
	if err != nil || pin == nil || len(pin.patch) != 3 || pin.patch[2]["path"] != "/spec/ref/digest" || pin.patch[2]["value"] != intent.OperatorChartDigest {
		t.Fatal("expected conditional chart pin", err)
	}
	ref["tag"] = "latest"
	if _, err = k.inspect(api.expected[sourceID], source); err == nil {
		t.Fatal("ambiguous operator source accepted")
	}
	delete(ref, "tag")
	ref["digest"] = intent.OperatorChartDigest
	for _, o := range k.desired() {
		if o.Kind == "Deployment" {
			t.Fatal("deployment must be owned by Helm")
		}
		if o.Kind == "RoleBinding" && o.Metadata.Name == "chomage-operator" && field(api.live[key(o)]["subjects"].([]any)[0].(obj), "namespace") != intent.OperatorNamespace {
			t.Fatal("operator identity is outside system namespace")
		}
	}
	for _, rule := range api.live["Role/chomage-system/chomage-operator-install"]["rules"].([]any) {
		for _, r := range rule.(obj)["resources"].([]any) {
			switch r {
			case "secrets", "deployments", "replicasets", "pods", "events":
			default:
				t.Fatalf("unexpected installer grant %s", r)
			}
		}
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
		t.Fatal("unobserved HelmRelease was accepted", err)
	}
	release["status"] = obj{"conditions": []any{obj{"type": "Stalled", "status": "True", "reason": "RetriesExceeded", "observedGeneration": float64(1)}}}
	if pending, err := k.postconditions(ctx, oid); err != nil || pending != operatorStalled {
		t.Fatal("exhausted Helm retries should stop the wait", pending, err)
	}
	child(release, "metadata")["generation"] = float64(2)
	if pending, err := k.postconditions(ctx, oid); err != nil || pending != operatorPending {
		t.Fatal("stale failure blocked the new HelmRelease generation", pending, err)
	}
	child(release, "metadata")["generation"] = float64(1)
	release["status"] = obj{"observedGeneration": float64(1), "conditions": []any{obj{"type": "Ready", "status": "True", "observedGeneration": float64(1)}}, "lastAttemptedRevisionDigest": intent.OperatorChartDigest, "lastAttemptedRevision": intent.OperatorChartVersion + "+" + strings.TrimPrefix(intent.OperatorChartDigest, "sha256:")[:12]}
	if pending, err := k.postconditions(ctx, oid); err != nil || pending != "" {
		t.Fatal("controller failed verification", pending, err)
	}
	if changes, err := k.inspectAll(ctx, k.desired()); err != nil || len(changes) != 0 {
		t.Fatal("controller installation was not idempotent", err)
	}
	// Upgrade a previously installed operator without replacing its release.
	spec := child(release, "spec")
	retry := obj{"name": "RetryOnFailure", "retryInterval": "1m"}
	for _, phase := range []string{"install", "upgrade"} {
		if !reflect.DeepEqual(spec[phase], obj{"crds": "Skip", "strategy": retry}) {
			t.Fatal("missing operator retry strategy", phase)
		}
		delete(child(spec, phase), "strategy")
	}
	child(spec, "install")["strategy"] = obj{"name": "RemediateOnFailure"}
	if _, err := k.inspectAll(ctx, k.desired()); err == nil {
		t.Fatal("overwrote a custom strategy")
	}
	delete(child(spec, "install"), "strategy")
	changes, err = k.inspectAll(ctx, k.desired())
	must(t, err)
	if len(changes) != 1 || changes[0].create || key(changes[0].object) != id {
		t.Fatal("expected only the operator policy patch")
	}
	patch := append(conditional(api.expected[id], release).patch,
		obj{"op": "add", "path": "/spec/install/strategy", "value": retry},
		obj{"op": "add", "path": "/spec/upgrade/strategy", "value": retry})
	if !reflect.DeepEqual(changes[0].patch, patch) {
		t.Fatal("unexpected operator repair scope")
	}
	must(t, k.apply(ctx, changes[0]))
	if again, err := k.inspectAll(ctx, k.desired()); err != nil || len(again) != 0 {
		t.Fatal("operator retry patch repeated", err)
	}
	delete(api.live, id)
	api.releases = []any{obj{"metadata": obj{"name": "existing-app"}}}
	changes, err = k.inspectAll(ctx, k.desired())
	if err != nil || len(changes) != 1 || !changes[0].create || key(changes[0].object) != id {
		t.Fatal("expected only the missing bootstrap release", err)
	}
	must(t, k.apply(ctx, changes[0]))
}
