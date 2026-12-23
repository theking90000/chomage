package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/core/definitions"
	"github.com/theking90000/chomage/distribution"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const machineRead = `[{"apiGroups":["chomage.dev"],"resources":["machines"],"verbs":["get","list","watch"]}]`

func TestRuntimeRules(t *testing.T) {
	for _, raw := range []string{
		"null", `[{}]`, `[{"apiGroups":[""],"resources":["secrets"],"verbs":["get"]}]`,
		strings.Replace(machineRead, "machines", "keys", 1),
		strings.Replace(machineRead, "machines", "*", 1),
		strings.Replace(machineRead, "machines", "machines/finalizers", 1),
		strings.Replace(machineRead, "machines", "applications/status", 1),
		strings.Replace(machineRead, "chomage.dev", "other.chomage.dev", 1),
		strings.Replace(machineRead, `"verbs"`, `"subjects":[],"verbs"`, 1),
		strings.Replace(machineRead, `"verbs"`, `"verbs":["delete"],"verbs"`, 1),
		strings.Replace(machineRead, `"verbs"`, `"resourceNames":[],"verbs"`, 1),
	} {
		if _, err := readRules(raw, distribution.Catalog()); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	// RBAC cannot limit patch to a finalizer, constrain a derived child's owner
	// on create or compare its old and new identity on update or delete.
	for _, verb := range []string{"create", "patch", "update", "delete", "deletecollection", "bind", "escalate", "*"} {
		if _, err := readRules(strings.Replace(machineRead, "get", verb, 1), distribution.Catalog()); err == nil {
			t.Errorf("accepted %s", verb)
		}
	}
}

func runtimeFixture(t *testing.T) (*client, *fakeAPI, runtimeGrant) {
	t.Helper()
	k, f := fixture(t, "complete", true)
	pin := exampleApplication()
	const name = "example"
	pin.Namespace = coreapi.IsolatedNamespace
	pin.Digest = testPlatform().Digest
	k.config.Applications[name] = pin
	k.charts = map[string]map[string]string{name: {runtimeRules: machineRead}}
	must(t, k.bindScope())
	k.uids = map[string]string{}
	for id, o := range f.live {
		k.uids[id] = field(o, "metadata", "uid")
	}
	add := func(o kubernetes.Object) obj {
		id := key(o)
		f.expected[id], f.live[id] = o, serverObject(t, o)
		return f.live[id]
	}
	app := kubernetes.Resource(distribution.APIVersion("Application"), "Application", coreapi.DefaultWorkloads, name, obj{"spec": obj{"namespace": pin.Namespace, "version": pin.Version, "digest": pin.Digest, "package": obj{"registry": pin.Package.Registry, "name": pin.Package.Name}}})
	app.Metadata.Labels = map[string]string{"kustomize.toolkit.fluxcd.io/name": flux.Binding, "kustomize.toolkit.fluxcd.io/namespace": coreapi.DefaultSync}
	add(app)
	g, err := k.releaseIdentity(t.Context(), name)
	must(t, err)
	g.rules, err = readRules(machineRead, distribution.Catalog())
	must(t, err)
	r := k.config.Registries[pin.Package.Registry]
	path, ok := r.Path(pin.Package)
	if !ok || g.uid == "" {
		t.Fatal("missing verified identity")
	}
	hr := add(kubernetes.Resource("helm.toolkit.fluxcd.io/v2", "HelmRelease", coreapi.DefaultWorkloads, name, obj{"spec": definitions.ReleaseSpec(name, g.uid, pin, r, path)}))
	child(hr, "metadata")["ownerReferences"] = []any{obj{"apiVersion": app.APIVersion, "kind": "Application", "controller": true, "uid": g.uid, "name": name}}
	child(hr, "metadata")["generation"] = float64(1)
	hr["status"] = obj{"lastAttemptedRevisionDigest": g.digest, "observedGeneration": float64(1), "conditions": []any{obj{"type": "Ready", "status": "True", "observedGeneration": float64(1)}}}
	for _, o := range flux.WorkloadAccess(k.config.Cluster.Trust.SystemUID, coreapi.ApplicationNamespace(name), g.uid) {
		if o.Kind == "ServiceAccount" {
			add(o)
		}
	}
	for _, o := range flux.Owned(k.config, flux.RuntimePolicies(k.config.Cluster.Trust.SystemUID)) {
		k.uids[key(o)] = field(add(o), "metadata", "uid")
	}
	for _, o := range g.objects(k.config) {
		f.expected[key(o)] = o
	}
	k.request = func(ctx context.Context, method, path string, b []byte) ([]byte, error) {
		if method == "PATCH" && strings.Contains(path, "/helmreleases/example?dryRun=All&") {
			if strings.Contains(string(b), "9m") {
				return nil, apierrors.NewForbidden(schema.GroupResource{Resource: "helmreleases"}, name, errRole)
			}
			return nil, nil
		}
		if method == "DELETE" {
			for _, o := range g.objects(k.config) {
				if path != collection(o)+"/"+o.Metadata.Name {
					continue
				}
				id := key(o)
				var req obj
				must(t, json.Unmarshal(b, &req))
				for _, fieldName := range []string{"uid", "resourceVersion"} {
					if field(req, "preconditions", fieldName) != field(f.live[id], "metadata", fieldName) {
						t.Fatal("missing delete precondition")
					}
				}
				f.writes = append(f.writes, "remove "+id)
				delete(f.live, id)
				return nil, nil
			}
		}
		return f.run(ctx, method, path, b)
	}
	return k, f, g
}

func TestRuntimeGrantLifecycle(t *testing.T) {
	k, f, g := runtimeFixture(t)
	reconcile := func(plan bool) Result {
		t.Helper()
		var out Result
		must(t, k.reconcileAccess(t.Context(), plan, &out))
		return out
	}
	proposed := strings.Join(reconcile(true).Proposed, " ")
	for _, part := range []string{g.digest, "machines", coreapi.ApplicationAccount(g.uid), coreapi.DefaultWorkloads} {
		if !strings.Contains(proposed, part) {
			t.Fatal("incomplete review", proposed)
		}
	}
	if err := k.reconcileAccess(t.Context(), false, &Result{}); err == nil || len(f.writes) != 0 {
		t.Fatal("chart approved its own rules")
	}
	approvals := 0
	k.approve = func(_ context.Context, question string) error {
		if !strings.Contains(question, "machines") || !strings.Contains(question, g.uid) {
			t.Fatal("wrong review")
		}
		approvals++
		return nil
	}
	objects := g.objects(k.config)
	role, binding := key(objects[0]), key(objects[1])
	// An interrupted bootstrap can leave a policy parameter with no subject.
	request := k.request
	k.request = func(ctx context.Context, method, path string, b []byte) ([]byte, error) {
		if method == "PATCH" {
			return nil, errRequest
		}
		return request(ctx, method, path, b)
	}
	if err := k.reconcileAccess(t.Context(), false, &Result{}); err == nil || len(f.writes) != 1 || f.live[role] == nil || f.live[binding] != nil {
		t.Fatal("activated before admission", f.writes, err)
	}
	k.request = request
	reconcile(false)
	if len(reconcile(false).Proposed) != 0 || len(f.writes) != 2 || approvals != 2 || f.live[binding] == nil {
		t.Fatal("did not converge with a fresh approval", f.writes)
	}
	f.incomplete = true
	delete(k.config.Applications, g.name)
	must(t, k.bindScope())
	if err := k.reconcileAccess(t.Context(), false, &Result{}); err == nil || len(f.writes) != 2 {
		t.Fatal("withdrew on incomplete inventory")
	}
	f.incomplete = false
	if !strings.Contains(strings.Join(reconcile(true).Proposed, " "), "withdraw "+g.describe()) {
		t.Fatal("withdrawal omitted subject or rules")
	}
	reconcile(false)
	if len(f.writes) != 4 || f.writes[2] != "remove "+binding || f.writes[3] != "remove "+role {
		t.Fatal("removed the interlock before revocation", f.writes)
	}
}

func TestRuntimeGrantIdentity(t *testing.T) {
	k, f, g := runtimeFixture(t)
	objs := g.objects(k.config)
	role, binding := key(objs[0]), key(objs[1])
	hr := f.live["HelmRelease/chomage-apps/example"]
	child(hr, "status")["lastAttemptedRevisionDigest"] = "other"
	if p, err := k.accessChanges(t.Context()); err != nil || len(p.apply) != 0 || len(p.pending) == 0 {
		t.Fatal("accepted stale HelmRelease", err)
	}
	child(hr, "status")["lastAttemptedRevisionDigest"] = g.digest
	k.approve = func(context.Context, string) error {
		child(hr, "spec")["values"] = obj{"command": "different"}
		return nil
	}
	if err := k.reconcileAccess(t.Context(), false, &Result{}); !errors.Is(err, errConcurrent) || len(f.writes) != 0 {
		t.Fatal("did not recheck release after approval", err)
	}
	delete(child(hr, "spec"), "values")
	f.live[role], f.live[binding] = serverObject(t, objs[0]), serverObject(t, objs[1])
	f.live[binding]["subjects"].([]any)[0].(obj)["name"] = "foreign"
	if _, err := k.accessChanges(t.Context()); err == nil {
		t.Fatal("accepted changed subject")
	}
	f.live[binding] = serverObject(t, objs[1])
	child(f.live["Application/chomage-apps/example"], "metadata")["uid"] = "30384f4d-bd1f-46a9-9b06-128ec2fae63d"
	if p, err := k.accessChanges(t.Context()); err != nil || len(p.remove) != 2 || len(p.apply) != 0 || len(p.pending) == 0 {
		t.Fatal("replacement inherited access", err)
	}
	pin := k.config.Applications[g.name]
	pin.Digest = "sha256:" + strings.Repeat("a", 64)
	k.config.Applications[g.name] = pin
	if p, err := k.accessChanges(t.Context()); err != nil || len(p.remove) != 2 || len(p.apply) != 0 || len(p.pending) == 0 {
		t.Fatal("upgrade inherited access", err)
	}
	must(t, k.bindScope())
	// The new pin may introduce a CRD needed by a pending extension sync.
	// Withdrawal must not wait for the chart to change or contact the new Registry.
	k.charts = nil
	var out Result
	must(t, k.withdrawReplacedRuntime(t.Context(), &out))
	if len(f.writes) != 2 || out.Pending == "" || f.live[binding] != nil || f.live[role] != nil {
		t.Fatal("stalled the upgrade", f.writes)
	}
}

func TestRuntimeGrantRecovery(t *testing.T) {
	k, f, g := runtimeFixture(t)
	for _, o := range g.objects(k.config) {
		f.live[key(o)] = serverObject(t, o)
	}
	// A failed read must never unlock the release. A verified deletion must,
	// even while the Registry cannot be reached to approve a replacement.
	k.charts = nil
	request := k.request
	k.request = func(ctx context.Context, method, path string, b []byte) ([]byte, error) {
		if strings.HasSuffix(path, "/helmreleases/example") {
			return nil, errRequest
		}
		return request(ctx, method, path, b)
	}
	if p, err := k.accessChanges(t.Context()); err == nil || len(p.remove) != 0 {
		t.Fatal("unlocked on failed read", err)
	}
	k.request = request
	delete(f.live, "HelmRelease/chomage-apps/example")
	if p, err := k.accessChanges(t.Context()); err != nil || len(p.remove) != 2 || len(p.apply) != 0 {
		t.Fatal("locked release cannot be repaired", err)
	}
}

func TestRuntimeGrantTargetWithdrawal(t *testing.T) {
	k, f, g := runtimeFixture(t)
	g.rules[0].APIGroups = []string{"http.example.org"}
	g.rules[0].Resources = []string{"httpmessages"}
	for _, o := range g.objects(k.config) {
		f.live[key(o)] = serverObject(t, o)
	}
	request := k.request
	k.request = func(ctx context.Context, method, path string, b []byte) ([]byte, error) {
		if strings.HasSuffix(path, "/applications") {
			return nil, errRequest
		}
		return request(ctx, method, path, b)
	}
	if p, err := k.accessChanges(t.Context()); err != nil || len(p.remove) != 0 || len(p.pending) == 0 {
		t.Fatal("withdrew on failed discovery", err)
	}
	k.request = request
	// An empty verified inventory proves the provider has gone. This
	// consumer still has a Role, even though its Application is missing.
	delete(f.live, "Application/chomage-apps/example")
	if p, err := k.accessChanges(t.Context()); err != nil || len(p.remove) != 2 || len(p.apply) != 0 {
		t.Fatal("retained rights to a withdrawn API", p.pending, err)
	}
}
