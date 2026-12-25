package rbac

import (
	"encoding/json"
	"io"
	"reflect"
	"slices"
	"testing"
	"time"

	v1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"

	"github.com/theking90000/chomage/base"
	auth "github.com/theking90000/chomage/packages/authorization"
)

const generated = "chomage-g-a77vobr35qmzydpyy545m64ithdg5hjhiqwrjrv37wyc45iw74va"

var now = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
var target = Right{
	Capability:   Operation{actionPrefix + "list", Target{Cluster: "primary", Namespace: "data", Group: "reports.example", Resource: "reports"}},
	NamespaceUID: "ns-42", APIAssignment: "api-9", Principal: "p-7", Release: "release-a",
	AccountNamespace: "inventory", AccountName: "inventory-reader", AccountUID: "sa-1",
}

func TestCompile(t *testing.T) {
	p, ok := target.compile()
	if !ok || p.role.Name != generated || p.binding.Name != generated {
		t.Fatal("descriptor fixture failed")
	}
	rule := v1.PolicyRule{Verbs: []string{"list"}, APIGroups: []string{"reports.example"}, Resources: []string{"reports"}}
	subject := v1.Subject{Kind: "ServiceAccount", Namespace: "inventory", Name: "inventory-reader"}
	if !reflect.DeepEqual(p.role.Rules, []v1.PolicyRule{rule}) || !slices.Equal(p.binding.Subjects, []v1.Subject{subject}) ||
		p.binding.RoleRef != (v1.RoleRef{APIGroup: v1.GroupName, Kind: "Role", Name: generated}) {
		t.Fatal("broadened projection")
	}
	for _, edit := range []func(*Right){
		func(r *Right) { r.Capability.Target.Name = "filter" },
		func(r *Right) { r.Capability.Target.Group = v1.GroupName },
		func(r *Right) { r.Capability.Target.Resource = "reports/status" },
		func(r *Right) { r.Capability.Target.Resource = "*" },
		func(r *Right) { r.Capability.Target.Subresource = "status" },
		func(r *Right) { r.Capability.Action = actionPrefix + "bind" },
		func(r *Right) { r.Capability.Action = "other/list" },
	} {
		r := target
		edit(&r)
		if _, ok = r.compile(); ok {
			t.Fatal("unsupported operation")
		}
	}
	r := target
	r.Capability.Action = actionPrefix + "patch"
	r.Capability.Target.Subresource = "status"
	r.Capability.Target.Name = "only"
	status, ok := r.compile()
	if !ok || status.role.Rules[0].Resources[0] != "reports/status" || status.role.Rules[0].ResourceNames[0] != "only" {
		t.Fatal("wrong restriction")
	}
	r = target
	r.AccountUID = "replacement"
	other, _ := r.compile()
	if other.role.Name == generated || other.binding.RoleRef.Name == generated {
		t.Fatal("reused role")
	}
}

type request struct {
	Right
	Bound, Assigned auth.Requirement
	Evidence        auth.Evidence
}

func testRequest(t *testing.T) request {
	c := target.Capability.exact()
	assigned := auth.Requirement{By: "api-owner", Subject: "recipient", Relation: "apis.example/assigned", Object: auth.Object{Term: "capability"}}
	bound := auth.Requirement{By: "scope-verifier", Subject: "capability", Relation: "access.example/memberOf", Object: auth.Object{Ref: "data-collection-reads"}}
	origin := auth.Requirement{By: "release-verifier", Subject: "recipient", Relation: "applications.example/fromRegistry", Object: auth.Object{Ref: "trusted-registry"}}
	root := auth.Root{ID: "read-assigned-collections", Grant: auth.Grant{Subject: "allocator", Delegate: true, Require: []auth.Requirement{origin, assigned, bound}}}
	body, _ := json.Marshal(auth.ApprovalSet{Scope: "home", Issuer: "owner", Revision: 1, Grants: []auth.Root{root}})
	policy, err := (auth.Source{Publisher: "owner"}).VerifyPolicy(t.Context(), "home", auth.Document{Publisher: "owner", Bytes: body})
	if err != nil {
		t.Fatal(err)
	}
	p, op := auth.Endpoint{Ref: target.Principal}, auth.Endpoint{Capability: &c}
	fact := func(by, relation string, subject, object auth.Endpoint) auth.Observation {
		inputs := map[string]string{"assignment-7": "31", "api-9": "41", "ceiling-2": "5"}
		return auth.Observation{By: by, Relationship: auth.Relationship{Subject: subject, Relation: relation, Object: object},
			Status: auth.Status{State: "Present", Inputs: inputs, ValidUntil: "2030-01-01T01:00:00Z"}, Current: inputs}
	}
	e := auth.Evidence{Scope: "home", Time: auth.Window{Earliest: now, Latest: now}, Policy: policy, Complete: true, Mandatory: auth.Allowed,
		Intent:   &auth.Intent{Recipient: target.Principal, Capability: c, Assignment: target.Release, RequestAssignment: target.Release},
		Children: []auth.Issued{{ID: "leaf", Issuer: "allocator", Child: auth.Child{Parent: root.ID, Grant: auth.Grant{Subject: target.Principal, Use: true, Capability: &c}}}},
		Facts: []auth.Observation{
			fact("publisher", actionPrefix+"requests", p, op),
			fact(origin.By, origin.Relation, p, auth.Endpoint{Ref: origin.Object.Ref}),
			fact(assigned.By, assigned.Relation, p, op),
			fact(bound.By, bound.Relation, op, auth.Endpoint{Ref: bound.Object.Ref}),
		},
	}
	return request{target, bound, assigned, e}
}

func TestLifecycle(t *testing.T) {
	p, ok := target.compile()
	if !ok {
		t.Fatal("invalid fixture")
	}
	live := observed{}
	want := intent{pair: p}
	step := func(verb, resource string) difference {
		t.Helper()
		d, status := live.compare(want)
		if status.State != base.Pending || d.Verb != verb || d.Resource != resource {
			t.Fatalf("want %s %s, got %+v %v", verb, resource, d, status)
		}
		return d
	}
	step("create", "roles")
	live.role = p.role.DeepCopy()
	live.role.UID, live.role.ResourceVersion = "role", "1"
	step("create", "rolebindings")
	live.binding = p.binding.DeepCopy()
	live.binding.UID, live.binding.ResourceVersion = "binding", "2"
	if _, status := live.compare(want); status.State != base.Converged {
		t.Fatal(status)
	}
	want.retire = true
	for _, resource := range []string{"rolebindings", "roles"} {
		opts := step("delete", resource).deletion()
		var obj metav1.Object = live.role
		if resource == "rolebindings" {
			obj = live.binding
			live.binding = nil
		} else {
			live.role = nil
		}
		if *opts.Preconditions.UID != obj.GetUID() || *opts.Preconditions.ResourceVersion != obj.GetResourceVersion() || *opts.PropagationPolicy != metav1.DeletePropagationBackground {
			t.Fatal("unsafe deletion")
		}
	}
	if _, status := live.compare(want); status.State != base.Converged {
		t.Fatal(status)
	}
}

func TestSharedRight(t *testing.T) {
	for _, first := range []bool{false, true} {
		desired := map[string]intent{}
		for _, retire := range []bool{first, !first} {
			if err := addRight(desired, target, "primary", "data", "ns-42", retire); err != nil {
				t.Fatal(err)
			}
		}
		if len(desired) != 1 || desired[generated].retire {
			t.Fatal("retiring a justified pair")
		}
		if err := addRight(desired, target, "primary", "data", "replacement", false); err == nil {
			t.Fatal("accepted a replacement namespace")
		}
	}
}

func TestEligibility(t *testing.T) {
	control := Identity{"writer", "writer-uid"}
	for _, tc := range []struct {
		name string
		edit func(*request)
		want auth.Verdict
	}{
		{"complete grant", func(*request) {}, auth.Allowed},
		{"stale assignment", func(r *request) { r.Evidence.Facts[2].Current = nil }, auth.Unknown},
		{"name reuse", func(r *request) { r.Release = "changed" }, auth.Blocked},
		{"API replacement", func(r *request) { r.APIAssignment = "api-10" }, auth.Unknown},
		{"self", func(r *request) { r.AccountUID = control.UID }, auth.Blocked},
		{"incomplete power", func(r *request) { r.Evidence.Mandatory = auth.Blocked }, auth.Blocked},
		{"expiry", func(r *request) { r.Evidence.Children[0].Until = "2030-01-01T00:01:00Z" }, auth.Blocked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := testRequest(t)
			tc.edit(&r)
			if got := r.eligible(r.Evidence, "publisher", r.Bound, r.Assigned, control); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestEnvironmentRequired(t *testing.T) {
	if _, err := (Reconciler{}).Reconcile(t.Context()); err == nil {
		t.Fatal("accepted missing Resources environment")
	}
}

// A fresh read must confirm a committed write even when the response was lost.
func TestLostResponse(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	p, _ := target.compile()
	d, _ := observed{}.compare(intent{pair: p})
	role := p.role.DeepCopy()
	role.UID, role.ResourceVersion = "role", "1"
	env := environment{api: fake.NewSimpleDynamicClient(scheme, role), namespace: "data"}
	status, err := env.verify(t.Context(), d, io.ErrUnexpectedEOF)
	if err != nil || status.State != base.Pending {
		t.Fatalf("unconfirmed write: %v %v", status, err)
	}
}
