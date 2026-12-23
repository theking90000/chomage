package delivery

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/integrations/flux/release"
	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

const opaqueName = "opaque-example"

func credentialFixture(t *testing.T) (*client, *fakeAPI, consumer, []byte) {
	t.Helper()
	k, f, g := runtimeFixture(t)
	k.config.Applications[coreapi.PlatformName] = testPlatform()
	k.charts[g.name] = map[string]string{credentialImage: "registry.example.org/product/consumer@sha256:" + strings.Repeat("a", 64)}
	k.config.KeyDeliveries = map[string]coreapi.KeyDelivery{opaqueName: {Application: g.name, Revision: "sha256:" + strings.Repeat("b", 64)}}
	must(t, k.bindScope())
	for _, o := range flux.Owned(k.config, flux.CredentialPolicies(k.config.Cluster.Trust.SystemUID)) {
		f.expected[key(o)] = o
		f.live[key(o)] = serverObject(t, o)
		k.uids[key(o)] = field(f.live[key(o)], "metadata", "uid")
	}
	b, err := k.selectedConsumer(t.Context(), opaqueName)
	must(t, err)
	raw := make([]byte, 32)
	_, err = rand.Read(raw)
	must(t, err)
	t.Cleanup(func() { clear(raw) })
	k.projectOpaque = func(name string, request coreapi.KeyDelivery, use func([]byte) error) error {
		if request.Application == "" || request != k.config.KeyDeliveries[name] {
			t.Fatal("unbound projection")
		}
		return use(raw)
	}
	space := flux.Owned(k.config, []kubernetes.Object{flux.CredentialNamespace(b.Key)})[0]
	for _, o := range []kubernetes.Object{space, k.consumerPod(b, true), k.payload(b, raw)} {
		f.expected[key(o)] = o
	}
	request := k.request
	k.request = func(ctx context.Context, method, path string, body []byte) ([]byte, error) {
		if _, target, ok := strings.Cut(path, "/namespaces/"); ok && strings.HasPrefix(target, "chomage-key-") && strings.Contains(target, "/") {
			ns, _, _ := strings.Cut(target, "/")
			if strings.Contains(path, "?dryRun=All") {
				var probe obj
				must(t, json.Unmarshal(body, &probe))
				if probe["data"] != nil {
					t.Fatal("sent credential in dry run")
				}
				if probe["immutable"] == false {
					return nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, "payload-check", errRole)
				}
				return nil, nil
			}
			if method == "GET" {
				for _, kind := range []string{"Secret", "Pod", "RoleBinding"} {
					api := "v1"
					if kind == "RoleBinding" {
						api = rbac
					}
					if path != collection(kubernetes.Resource(api, kind, ns, "", nil)) {
						continue
					}
					items := []any{}
					for _, o := range f.live {
						if o["kind"] == kind && field(o, "metadata", "namespace") == ns {
							items = append(items, o)
						}
					}
					return encode(t, obj{"kind": kind + "List", "apiVersion": api, "metadata": obj{}, "items": items}), nil
				}
			}
			if method == "PATCH" {
				var ops []obj
				must(t, json.Unmarshal(body, &ops))
				if len(ops) != 3 || !reflect.DeepEqual(ops[2], obj{"op": "remove", "path": "/spec/schedulingGates"}) {
					t.Fatal("unexpected gate patch")
				}
				id := "Pod/" + ns + "/" + flux.CredentialConsumer
				ungated := f.expected[id]
				delete(child(ungated.Fields, "spec"), "schedulingGates")
				f.expected[id] = ungated
			}
			if method == "DELETE" {
				for id, o := range f.expected {
					if path != collection(o)+"/"+o.Metadata.Name {
						continue
					}
					var req obj
					must(t, json.Unmarshal(body, &req))
					for _, part := range []string{"uid", "resourceVersion"} {
						if field(req, "preconditions", part) != field(f.live[id], "metadata", part) {
							t.Fatal("unguarded deletion")
						}
					}
					if req["gracePeriodSeconds"] != nil {
						t.Fatal("forced deletion")
					}
					if o.Kind == "Pod" {
						child(f.live[id], "metadata")["deletionTimestamp"] = "2026-01-01T10:00:00Z"
					} else {
						delete(f.live, id)
					}
					f.writes = append(f.writes, "remove "+id)
					return nil, nil
				}
			}
		}
		return request(ctx, method, path, body)
	}
	return k, f, b, raw
}

func markConsumed(pod obj) {
	spec := child(pod, "spec")
	spec["nodeName"] = "node-one"
	spec["serviceAccount"] = "default"
	spec["tolerations"] = []any{obj{"key": "node.kubernetes.io/not-ready", "operator": "Exists", "effect": "NoExecute", "tolerationSeconds": float64(300)}}
	pod["status"] = obj{"phase": "Running", "conditions": []any{obj{"type": "Ready", "status": "True"}},
		"containerStatuses": []any{obj{"name": "consumer", "ready": true, "state": obj{"running": obj{}}}}}
}

func TestCredentialLifecycle(t *testing.T) {
	k, f, b, raw := credentialFixture(t)
	reconcile := func(plan bool) Result {
		t.Helper()
		var out Result
		must(t, k.reconcileCredentials(t.Context(), plan, &out))
		if strings.Contains(string(encode(t, out)), base64.StdEncoding.EncodeToString(raw)) {
			t.Fatal("secret in report")
		}
		return out
	}
	proposed := reconcile(true)
	if len(proposed.Proposed) != 1 || !strings.Contains(proposed.Proposed[0], b.describe()) || len(f.writes) != 0 {
		t.Fatal("incomplete or mutating plan")
	}
	if k.reconcileCredentials(t.Context(), false, &Result{}) == nil || len(f.writes) != 0 {
		t.Fatal("reference authorized its own delivery")
	}
	approvals := 0
	k.approve = func(_ context.Context, question string) error {
		if !strings.Contains(question, b.describe()) {
			t.Fatal("incomplete approval")
		}
		approvals++
		return nil
	}
	pod := key(k.consumerPod(b, true))
	secret := key(k.payload(b, nil))
	// Interrupt after the admitted Pod is read back but before it can run.
	request := k.request
	k.request = func(ctx context.Context, method, path string, body []byte) ([]byte, error) {
		if method == "PATCH" {
			return nil, errRequest
		}
		return request(ctx, method, path, body)
	}
	if k.reconcileCredentials(t.Context(), false, &Result{}) == nil || len(f.writes) != 3 || child(f.live[pod], "spec")["schedulingGates"] == nil {
		t.Fatal("unverified launch", f.writes)
	}
	k.request = request
	if out := reconcile(false); out.Pending == "" || approvals != 2 || child(f.live[pod], "spec")["schedulingGates"] != nil || out.Credentials[0].Ready {
		t.Fatal("activation without new approval or acknowledgement")
	}
	markConsumed(f.live[pod])
	if out := reconcile(false); out.Pending != "" || !out.Credentials[0].Ready || len(out.Proposed) != 0 || len(f.writes) != 4 || approvals != 2 {
		t.Fatal("not converged", f.writes)
	}
	// Simulate an explicit rotation. The previous projection must survive
	// both graceful termination and delayed readiness of the replacement.
	b.Revision = "sha256:" + strings.Repeat("c", 64)
	k.config.KeyDeliveries[opaqueName] = coreapi.KeyDelivery{Application: b.Application, Revision: b.Revision}
	must(t, k.bindScope())
	_, err := rand.Read(raw)
	must(t, err)
	next := k.payload(b, raw)
	f.expected[key(next)] = next
	if out := reconcile(false); out.Pending == "" || f.live[secret] == nil || f.live[key(next)] == nil || len(f.writes) != 6 {
		t.Fatal("unsafe rotation", f.writes)
	}
	if out := reconcile(false); out.Pending == "" || len(f.writes) != 6 {
		t.Fatal("did not wait for termination")
	}
	delete(f.live, pod)
	delete(k.uids, pod)
	f.expected[pod] = k.consumerPod(b, true)
	if out := reconcile(false); out.Pending == "" || f.live[secret] == nil || len(f.writes) != 8 {
		t.Fatal("retired before acknowledgement", f.writes)
	}
	markConsumed(f.live[pod])
	if out := reconcile(false); !out.Credentials[0].Ready || f.live[secret] != nil || len(f.writes) != 9 {
		t.Fatal("did not retire obsolete revision", f.writes)
	}
	delete(k.config.KeyDeliveries, opaqueName)
	must(t, k.bindScope())
	f.incomplete = true
	if k.reconcileCredentials(t.Context(), false, &Result{}) == nil || len(f.writes) != 9 {
		t.Fatal("withdrawal on incomplete evidence")
	}
	f.incomplete = false
	k.approve = nil
	k.projectOpaque = func(string, coreapi.KeyDelivery, func([]byte) error) error {
		t.Fatal("decrypted during withdrawal")
		return errProjection
	}
	if out := reconcile(false); out.Pending == "" || f.live[key(next)] == nil {
		t.Fatal("deleted projection before consumer stopped")
	}
	delete(f.live, pod)
	if out := reconcile(false); out.Pending != "" || f.live[key(next)] != nil || f.live["Namespace//"+b.namespace()] == nil {
		t.Fatal("failed to withdraw")
	}
	if out := reconcile(false); len(out.Proposed) > 0 || len(f.writes) != 11 {
		t.Fatal("withdrawal did not converge")
	}
}

func TestCredentialRefusals(t *testing.T) {
	k, f, b, raw := credentialFixture(t)
	const replacement = "30384f4d-bd1f-46a9-9b06-128ec2fae63d"
	account := kubernetes.Resource("v1", "ServiceAccount", coreapi.ApplicationNamespace(b.Application), coreapi.ApplicationAccount(replacement), nil)
	f.expected[key(account)] = account
	k.approve = func(context.Context, string) error {
		child(f.live["Application/chomage-apps/example"], "metadata")["uid"] = replacement
		return nil
	}
	if !errors.Is(k.reconcileCredentials(t.Context(), false, &Result{}), errConcurrent) || len(f.writes) != 0 {
		t.Fatal("replacement inherited delivery")
	}
	child(f.live["Application/chomage-apps/example"], "metadata")["uid"] = b.UID
	k.approve = func(context.Context, string) error { return nil }
	space := "Namespace//" + b.namespace()
	f.live[space] = serverObject(t, f.expected[space])
	binding := kubernetes.Resource(rbac, "RoleBinding", b.namespace(), "observer", obj{"roleRef": userRoleRef("Role", "observer")})
	role := kubernetes.Resource(rbac, "Role", b.namespace(), "observer", obj{"rules": []obj{{"apiGroups": []string{""}, "resources": []string{"pods"}, "verbs": []string{"create"}}}})
	for _, o := range []kubernetes.Object{binding, role} {
		f.expected[key(o)] = o
		f.live[key(o)] = serverObject(t, o)
	}
	check := func() {
		t.Helper()
		if k.reconcileCredentials(t.Context(), false, &Result{}) == nil || len(f.writes) != 0 {
			t.Fatal("unsafe credential delivery")
		}
	}
	check()
	rule := f.live[key(role)]["rules"].([]any)[0].(obj)
	rule["verbs"] = []any{"get"}
	rule["resources"] = []any{"secrets"}
	check()
	rule["resources"] = []any{"pods"}
	guard := "ValidatingAdmissionPolicy//" + flux.CredentialGuard
	delete(f.live, guard)
	check()
	f.live[guard] = serverObject(t, f.expected[guard])
	pod := key(k.consumerPod(b, true))
	f.live[pod] = serverObject(t, f.expected[pod])
	child(f.live[pod], "spec")["containers"].([]any)[0].(obj)["args"] = []any{"injected"}
	check()
	delete(f.live, pod)
	id := key(k.payload(b, nil))
	f.live[id] = serverObject(t, k.payload(b, raw))
	child(f.live[id], "data")["credential"] = base64.StdEncoding.EncodeToString([]byte{0})
	check()
	delete(f.live, id)
	delete(k.uids, id)
	must(t, k.reconcileCredentials(t.Context(), false, &Result{}))
	if len(f.writes) != 3 {
		t.Fatal("read-only Pod observation blocked delivery")
	}
}

func TestCredentialSwitch(t *testing.T) {
	k, f, b, raw := credentialFixture(t)
	old := k.consumerPod(b, false)
	oldSecret := k.payload(b, raw)
	for _, o := range []kubernetes.Object{k.credentialSpace(b.Key), old, oldSecret} {
		f.live[key(o)] = serverObject(t, o)
	}
	markConsumed(f.live[key(old)])
	// The newly requested Key sorts before the current one.
	next := b
	next.Key = "opaque-a"
	next.Revision = "sha256:" + strings.Repeat("c", 64)
	k.config.KeyDeliveries = map[string]coreapi.KeyDelivery{next.Key: {Revision: next.Revision, Application: b.Application}}
	must(t, k.bindScope())
	_, err := rand.Read(raw)
	must(t, err)
	for _, o := range []kubernetes.Object{k.credentialSpace(next.Key), k.consumerPod(next, true), k.payload(next, raw)} {
		f.expected[key(o)] = o
	}
	k.approve = func(context.Context, string) error { return nil }
	reconcile := func() Result {
		t.Helper()
		var out Result
		must(t, k.withdrawSupersededConsumers(t.Context(), false, &out))
		if out.Pending == "" {
			must(t, k.reconcileCredentials(t.Context(), false, &out))
		}
		return out
	}
	if k.exclusiveConsumer(t.Context(), next) == nil {
		t.Fatal("overlapping consumers allowed")
	}
	if out := reconcile(); out.Pending == "" || len(f.writes) != 1 || f.writes[0] != "remove "+key(old) {
		t.Fatal("did not withdraw old consumer first")
	}
	if out := reconcile(); out.Pending == "" || len(f.writes) != 1 {
		t.Fatal("ignored terminating consumer")
	}
	delete(f.live, key(old))
	if out := reconcile(); out.Pending == "" || f.live[key(oldSecret)] == nil {
		t.Fatal("retired old Key before consumption")
	}
	markConsumed(f.live[key(k.consumerPod(next, false))])
	if out := reconcile(); out.Pending != "" || f.live[key(oldSecret)] != nil || len(f.writes) != 6 {
		t.Fatal("did not retire obsolete Key", f.writes)
	}
}

func TestCredentialPublishedAuthority(t *testing.T) {
	k, f, b, _ := credentialFixture(t)
	k.approve = func(context.Context, string) error { return nil }
	id := key(k.consumerPod(b, true))
	k.verifySource = func(context.Context) error {
		if f.live[id] != nil {
			return errConcurrent
		}
		return nil
	}
	if !errors.Is(k.reconcileCredentials(t.Context(), false, &Result{}), errConcurrent) || len(f.writes) != 3 || child(f.live[id], "spec")["schedulingGates"] == nil {
		t.Fatal("released gate after published intent changed")
	}
	k.verifySource = context.Context.Err
	// During recovery both the requested object and its API may return
	// NotFound. A failed collection read does not prove a withdrawal.
	request := k.request
	k.request = func(ctx context.Context, method, path string, body []byte) ([]byte, error) {
		if strings.Contains(path, "/applications") {
			return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "applications"}, b.Application)
		}
		return request(ctx, method, path, body)
	}
	if k.withdrawSupersededConsumers(t.Context(), false, &Result{}) == nil || len(f.writes) != 3 {
		t.Fatal("stopped the consumer on a missing API")
	}
	k.request = request
	// A replacement may not be healthy yet. Confirmed UID change still
	// justifies stopping the previous consumer, never deleting its Secret.
	child(f.live["Application/chomage-apps/example"], "metadata")["uid"] = "30384f4d-bd1f-46a9-9b06-128ec2fae63d"
	delete(f.live, "HelmRelease/chomage-apps/example")
	var out Result
	must(t, k.withdrawSupersededConsumers(t.Context(), false, &out))
	if out.Pending == "" || len(f.writes) != 4 || f.live[key(k.payload(b, nil))] == nil {
		t.Fatal("obsolete approval survived UID change")
	}
}

func TestCredentialDependency(t *testing.T) {
	k, f, b, _ := credentialFixture(t)
	raw := []byte(httpDefinition(t))
	k.charts[b.Application][release.UpstreamCRDs] = `["upstream/http.yaml"]`
	k.upstream = map[string][][]byte{b.Application: {raw}}
	crd, err := upstreamObject(k.config, b.Application, b.UID, raw)
	must(t, err)
	f.expected[key(crd)] = crd
	k.approve = func(context.Context, string) error {
		t.Fatal("unapproved API enabled credential delivery")
		return errConsumer
	}
	var out Result
	must(t, k.reconcileCredentials(t.Context(), false, &out))
	if out.Pending == "" || len(f.writes) != 0 {
		t.Fatal("ignored a missing private API")
	}
}
