package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/editor/api"

	"github.com/theking90000/chomage/applications/networking/api"
	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/configuration/catalog"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/configuration/transactions"
	"github.com/theking90000/chomage/distribution"
	auth "k8s.io/api/authentication/v1"
	authz "k8s.io/api/authorization/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type reviewer struct {
	client.Client
	status auth.TokenReviewStatus
	decide func(authz.SubjectAccessReviewSpec) authz.SubjectAccessReviewStatus
}

func (r *reviewer) Create(_ context.Context, obj client.Object, _ ...client.CreateOption) error {
	switch review := obj.(type) {
	case *auth.TokenReview:
		if len(review.Spec.Audiences) == 1 && review.Spec.Audiences[0] == namespace {
			review.Status = r.status
		}
	case *authz.SubjectAccessReview:
		review.Status = r.decide(review.Spec)
	}
	return nil
}

func TestEditorBoundary(t *testing.T) {
	ctx := t.Context()
	user := auth.UserInfo{Username: "system:serviceaccount:trusted:client", UID: "client-uid", Groups: []string{"system:serviceaccounts"}, Extra: map[string]auth.ExtraValue{"example": {"value"}}}
	api := &reviewer{status: auth.TokenReviewStatus{Authenticated: true, User: user}}
	s := authorization{&server{binding: client.ObjectKey{Namespace: "sync"}, kube: api}, distribution.Catalog()}
	if _, err := s.authenticate(ctx, "Bearer token"); err == nil {
		t.Fatal("accepted default API audience")
	}
	api.status.Audiences = []string{namespace}
	subject, err := s.authenticate(ctx, "Bearer token")
	if err != nil {
		t.Fatal(err)
	}
	api.decide = func(spec authz.SubjectAccessReviewSpec) authz.SubjectAccessReviewStatus {
		a := spec.ResourceAttributes
		if spec.User != user.Username || spec.UID != user.UID || len(spec.Groups) != 1 || spec.Groups[0] != user.Groups[0] || len(spec.Extra["example"]) != 1 || spec.Extra["example"][0] != "value" ||
			a.Namespace != "sync" || a.Group != editorapi.GitGroup || a.Version != "v1" {
			t.Fatal("incorrect review subject or scope")
		}
		return authz.SubjectAccessReviewStatus{Allowed: a.Resource == "networkmembers.networking.chomage.dev" && a.Verb == "list" || a.Resource == "keys.chomage.dev" && a.Name == "peer" && a.Verb == "get" && a.Subresource == ""}
	}
	view, err := s.reads(ctx, subject, resources.ResourceID{})
	if err != nil || len(view.kinds) != 1 || view.kinds[catalog.GroupKind{Group: networkingapi.Group, Kind: "NetworkMember"}] == "" {
		t.Fatal("incorrect aggregate list", err)
	}
	// The same kind and name in a different group must never inherit list access.
	w := httptest.NewRecorder()
	view.list(w, httptest.NewRequest(http.MethodGet, "/v1/resources", nil), "base", specs{
		distribution.ID("NetworkMember", "peer"):                    {},
		{Group: coreapi.Group, Kind: "NetworkMember", Name: "peer"}: {"private": true},
	})
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "private") || !strings.Contains(w.Body.String(), "networking.chomage.dev/v1") {
		t.Fatal("aggregate list crossed API groups")
	}
	if _, err = s.reads(ctx, subject, distribution.ID("NetworkMember", "peer")); err != errAccess {
		t.Fatal("list granted get")
	}
	for _, group := range []string{"", coreapi.Group} {
		if _, err := s.reads(ctx, subject, resources.ResourceID{Group: group, Kind: "NetworkMember"}); err != errAccess {
			t.Fatal("authorized the same kind under another group")
		}
	}
	key := distribution.ID("Key", "peer")
	view, err = s.reads(ctx, subject, key)
	if err != nil || view.ciphertext {
		t.Fatal("unexpected ciphertext permission", err)
	}
	spec := map[string]any{"type": "wireguard", "encrypted": "withheld"}
	if visibleSpec(key, spec, view.ciphertext)["encrypted"] != nil || previewSpec(key, spec)["encrypted"] != nil || visibleSpec(key, spec, true)["encrypted"] != "withheld" {
		t.Fatal("incorrect key projection")
	}
	approval := s.approval(subject, grant{}, "base", nil)
	subject.UID = "replaced"
	if s.approval(subject, grant{}, "base", nil) == approval {
		t.Fatal("replaced account inherited review")
	}
}

func TestExternalEditorAccess(t *testing.T) {
	raw, err := os.ReadFile("../http/chart/crds/httpmessages.yaml")
	if err != nil {
		t.Fatal(err)
	}
	schemas, err := distribution.Catalog().Extend(map[string][]string{"web": {string(raw)}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	subject := authz.SubjectAccessReviewSpec{}
	id := resources.ResourceID{Group: "http.example.org", Kind: "HTTPMessage", Name: "welcome"}
	api := &reviewer{}
	s := authorization{&server{binding: client.ObjectKey{Namespace: "sync"}, kube: api}, schemas}
	allowed := false
	api.decide = func(spec authz.SubjectAccessReviewSpec) authz.SubjectAccessReviewStatus {
		a := spec.ResourceAttributes
		return authz.SubjectAccessReviewStatus{Allowed: a.Resource == editorapi.GitCatalog ||
			allowed && a.Group == editorapi.GitGroup && a.Resource == "httpmessages.http.example.org" &&
				(a.Verb == "list" || a.Name == id.Name && (a.Verb == "get" || a.Verb == "patch"))}
	}
	checks, err := requested([]transactions.Operation{{Group: id.Group, Kind: id.Kind, Name: id.Name, Op: "patch"}})
	if err != nil || len(checks) != 2 || s.preflight(ctx, subject, resources.ResourceID{}, checks) != nil {
		t.Fatal("external patch should reach the instance catalog", err)
	}
	if s.require(ctx, subject, checks) != errAccess {
		t.Fatal("catalog lookup authorized an edit")
	}
	if _, err := s.reads(ctx, subject, id); err != errAccess {
		t.Fatal("catalog lookup authorized a named read")
	}
	allowed = true
	if err := s.require(ctx, subject, checks); err != nil {
		t.Fatal(err)
	}
	view, err := s.reads(ctx, subject, resources.ResourceID{})
	if err != nil || len(view.kinds) != 1 || view.kinds[id.GroupKind()] != "http.example.org/v1alpha1" {
		t.Fatal("incorrect external visibility", err)
	}
	approval := s.approval(subject, grant{}, "base", []byte("diff"))
	s.schemas, err = distribution.Catalog().Extend(map[string][]string{
		"web": {strings.Replace(string(raw), "maxLength: 200", "maxLength: 100", 1)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.approval(subject, grant{}, "base", []byte("diff")) == approval {
		t.Fatal("review survived an external schema change")
	}
	s.schemas = distribution.Catalog()
	if s.require(ctx, subject, checks) != errAccess {
		t.Fatal("a stale grant authorized an unknown resource")
	}
}

func TestDeniedTransaction(t *testing.T) {
	api := &reviewer{status: auth.TokenReviewStatus{Authenticated: true, Audiences: []string{namespace}, User: auth.UserInfo{Username: "system:serviceaccount:trusted:writer", UID: "id"}}}
	s := server{binding: client.ObjectKey{Namespace: "sync"}, kube: api, busy: make(chan struct{}, 1)}
	// The second operation must stop the entire request before any Git access.
	body := `{"baseRevision":"base","operations":[{"op":"create","group":"networking.chomage.dev","kind":"Network","name":"home","spec":{}},{"op":"delete","group":"chomage.dev","kind":"Machine","name":"server"}]}`
	for _, code := range []int{403, 503} {
		calls := 0
		api.decide = func(spec authz.SubjectAccessReviewSpec) authz.SubjectAccessReviewStatus {
			calls++
			if spec.ResourceAttributes.Verb == "delete" {
				if code == 503 {
					return authz.SubjectAccessReviewStatus{Allowed: true, EvaluationError: "uncertain"}
				}
				return authz.SubjectAccessReviewStatus{}
			}
			return authz.SubjectAccessReviewStatus{Allowed: true}
		}
		req := httptest.NewRequest(http.MethodPost, "/v1/transactions/preview", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer token")
		w := httptest.NewRecorder()
		s.routes().ServeHTTP(w, req)
		if w.Code != code || calls != 3 {
			t.Fatalf("got %d after %d reviews", w.Code, calls)
		}
	}
}

func TestPlatformUpdateDelegation(t *testing.T) {
	app := distribution.ID("Application", coreapi.PlatformName)
	other := distribution.ID("Application", "welcome")
	policy := resources.ResourceID{Group: updaterapi.Group, Kind: "UpdatePolicy", Name: "release"}
	absent := specs{app: {}, other: {}}
	withPolicy := func(mode, interval string, targets ...any) specs {
		return specs{app: {}, other: {}, policy: {
			"mode": mode, "applications": targets, "interval": interval,
		}}
	}
	notify := withPolicy("Notify", "12h", app.Name)
	delegated := withPolicy("Automatic", "12h", app.Name)
	ordinary := withPolicy("Automatic", "12h", other.Name)
	shared := withPolicy("Automatic", "12h", other.Name, app.Name)
	for _, test := range []struct {
		op            string
		before, after specs
	}{
		{"create", absent, delegated},
		{"patch", notify, delegated},
		{"patch", delegated, notify},
		{"patch", ordinary, shared},
		{"patch", shared, ordinary},
		{"delete", delegated, absent},
	} {
		op := transactions.Operation{Op: test.op, Group: policy.Group, Kind: policy.Kind, Name: policy.Name}
		if _, err := additional(test.before, test.after, []transactions.Operation{op}); err != errAccess {
			t.Errorf("%s changed the updater's platform delegation", test.op)
		}
	}
	op := transactions.Operation{Op: "patch", Group: policy.Group, Kind: policy.Kind, Name: policy.Name}
	extra, err := additional(delegated, withPolicy("Automatic", "24h", app.Name), []transactions.Operation{op})
	if err != nil || len(extra) != 2 || extra[0] != (permission{app, "patch", ""}) || extra[1] != (permission{app, "patch", "platform"}) {
		t.Fatal("editing the schedule requires platform access", extra, err)
	}
	op.Op = "create"
	if extra, err := additional(absent, notify, []transactions.Operation{op}); err != nil || len(extra) != 0 {
		t.Fatal("notifications must not require platform patch access", extra, err)
	}
}

func TestProtectedTransitions(t *testing.T) {
	for _, test := range []struct {
		kind, name, field string
		old, next         any
		want              string
	}{
		{"Application", "chomage", "version", "1.0.0", "1.1.0", "platform"},
		{"Permission", "reader", "application", "one", "two", ""},
		{"Application", "ordinary", "version", "1.0.0", "1.1.0", ""},
		{"Cluster", "main", "repository", "old", "new", "deny"},
		{"Cluster", "main", "operator", nil, map[string]any{"selfUpdate": true}, "deny"},
		{"Registry", "mirror", "credential", "a", "b", "credential"},
		{"Registry", "mirror", "apiGroups", nil, map[string]any{"http.chomage.dev": "charts/http"}, "deny"},
		{"Key", "master", "type", "age", "wireguard", "deny"},
		{"Key", "recovery-wireguard", "type", "wireguard", "wireguard", "deny"},
		{"Key", "opaque-example", "type", "opaque", "opaque", "deny"},
		{"Key", "peer", "type", "wireguard", "wireguard", ""},
	} {
		id := distribution.ID(test.kind, test.name)
		before := specs{id: {test.field: test.old}}
		after := specs{id: {test.field: test.next}}
		ops := []transactions.Operation{{Op: "patch", Group: id.Group, Kind: id.Kind, Name: id.Name}}
		extra, err := additional(before, after, ops)
		got := ""
		if err != nil {
			got = "deny"
		} else if len(extra) != 0 {
			got = extra[0].subresource
		}
		if got != test.want {
			t.Errorf("%v %s got %q want %q", id, test.field, got, test.want)
		}
		after[distribution.ID("Network", "unexpected")] = map[string]any{}
		if _, err := additional(before, after, ops); err == nil {
			t.Fatal("allowed unrelated creation")
		}
	}
}

func TestNamespaceAuthority(t *testing.T) {
	id := distribution.ID("Application", "metrics")
	group := distribution.ID("Application", "monitoring")
	before := specs{id: {"namespace": group.Name, "version": "1.0.0"}}
	after := specs{id: {"namespace": group.Name, "version": "1.1.0", "digest": "sha256:" + strings.Repeat("a", 64)}}
	check := func(old, next specs, verb, scope string) {
		t.Helper()
		extra, err := additional(old, next, []transactions.Operation{{Group: id.Group, Kind: id.Kind, Name: id.Name, Op: verb}})
		if err != nil || len(extra) != 1 || extra[0] != (permission{group, verb, scope}) {
			t.Fatal("wrong deployment check", extra, err)
		}
	}
	check(nil, before, "create", "namespace")
	check(before, nil, "delete", "namespace")
	check(before, after, "patch", "pin")
	after[id]["values"] = map[string]any{"replicas": 3}
	check(before, after, "patch", "namespace")

	policy := resources.ResourceID{Group: updaterapi.Group, Kind: "UpdatePolicy", Name: "automatic"}
	after[policy] = map[string]any{"applications": []any{id.Name}, "mode": "Automatic"}
	extra, err := additional(specs{id: after[id]}, after, []transactions.Operation{{Group: policy.Group, Kind: policy.Kind, Name: policy.Name, Op: "create"}})
	if err != nil || len(extra) != 2 || extra[0] != (permission{id, "patch", ""}) || extra[1] != (permission{group, "patch", "namespace"}) {
		t.Fatal("automatic track bypassed application authorization", extra, err)
	}
	before[id]["namespace"] = coreapi.IsolatedNamespace
	if _, err := additional(before, nil, []transactions.Operation{{Group: id.Group, Kind: id.Kind, Name: id.Name, Op: "delete"}}); err != errAccess {
		t.Fatal("allowed deleting an isolated client", err)
	}
}
