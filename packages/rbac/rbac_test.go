package rbac

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"slices"
	"testing"
	"time"

	v1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	ktest "k8s.io/client-go/testing"

	"github.com/theking90000/chomage/base"
	auth "github.com/theking90000/chomage/packages/authorization"
	"github.com/theking90000/chomage/packages/resources"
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

func request(t *testing.T) Request {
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
	return Request{target, "publisher", bound, assigned, auth.Allowed, e}
}

type fixture struct {
	b      Boundary
	api    *fake.Clientset
	s      Snapshot
	end    time.Time
	writes []string
	lose   bool
}

func setup(t *testing.T) *fixture {
	f := &fixture{api: fake.NewSimpleClientset(), end: now.Add(time.Minute)}
	f.s = Snapshot{Time: auth.Window{Earliest: now, Latest: now}, Protected: auth.Allowed, Guarded: auth.Allowed, Requests: []Request{request(t)}}
	f.b = Boundary{Cluster: "primary", Namespace: "data", NamespaceUID: "ns-42", Scope: "home",
		Writer: Account{"control", "writer", "writer-uid"}, Guard: Account{"control", "guard", "guard-uid"}, Setup: Identity{"setup", "setup-uid"}, Reserved: []string{"guard-read"},
		API:     f.api.RbacV1(),
		Observe: func(context.Context, resources.Environment) (Snapshot, error) { return f.s, nil },
		Mandate: func(context.Context, Change) (auth.Verdict, time.Time, error) { return auth.Allowed, f.end, nil }}
	f.api.PrependReactor("create", "*", func(a ktest.Action) (bool, runtime.Object, error) {
		obj := a.(ktest.CreateAction).GetObject()
		m := obj.(metav1.Object)
		m.SetUID(types.UID("uid-" + a.GetResource().Resource))
		m.SetResourceVersion(fmt.Sprint(len(f.writes) + 1))
		f.writes = append(f.writes, "create "+a.GetResource().Resource)
		if f.lose {
			if err := f.api.Tracker().Create(a.GetResource(), obj, "data"); err != nil {
				t.Fatal(err)
			}
			return true, nil, io.ErrUnexpectedEOF
		}
		return false, nil, nil
	})
	f.api.PrependReactor("delete", "*", func(a ktest.Action) (bool, runtime.Object, error) {
		opts := a.(ktest.DeleteAction).GetDeleteOptions()
		if opts.Preconditions == nil || opts.Preconditions.UID == nil || opts.Preconditions.ResourceVersion == nil ||
			opts.PropagationPolicy == nil || *opts.PropagationPolicy != metav1.DeletePropagationBackground {
			t.Fatal("unsafe delete")
		}
		f.writes = append(f.writes, "delete "+a.GetResource().Resource)
		return false, nil, nil
	})
	return f
}

func (f *fixture) pass(t *testing.T, actor Identity, want base.State) {
	t.Helper()
	r, err := (Reconciler{f.b, actor}).Reconcile(t.Context())
	if err != nil || r.State != want {
		t.Fatalf("expected %d, got %+v %v", want, r, err)
	}
}

func TestLifecycle(t *testing.T) {
	f := setup(t)
	writer := f.b.Writer.identity()
	f.lose = true
	f.pass(t, writer, base.Pending)
	f.lose = false
	f.pass(t, writer, base.Pending)
	f.pass(t, writer, base.Converged)
	f.s.Withdrawals = []Withdrawal{{Right: target, AllPaths: true}}
	f.pass(t, writer, base.Converged)
	f.s.Requests = nil
	f.s.Withdrawals = nil
	f.pass(t, writer, base.Unknown)
	if len(f.writes) != 2 {
		t.Fatal("changed converged or uncertain access")
	}
	f.s.Withdrawals = []Withdrawal{{Right: target, SharedEnd: true}}
	f.pass(t, writer, base.Pending)
	f.pass(t, writer, base.Pending)
	f.pass(t, writer, base.Converged)
	if !slices.Equal(f.writes, []string{"create roles", "create rolebindings", "delete rolebindings", "delete roles"}) {
		t.Fatal(f.writes)
	}
}

func TestSetup(t *testing.T) {
	f := setup(t)
	writer := f.b.Writer.identity()
	f.s.Requests = nil
	f.s.Infrastructure = []Infrastructure{
		{Name: "guard-read", Owner: "owner", NamespaceUID: f.b.NamespaceUID, Account: f.b.Guard, Authority: auth.Allowed,
			Rules: []v1.PolicyRule{{APIGroups: []string{v1.GroupName}, Resources: []string{"roles", "rolebindings"}, Verbs: []string{"get", "list"}}}},
		{Name: writerRole, Owner: "owner", NamespaceUID: f.b.NamespaceUID, Account: f.b.Writer, Rules: WriterRules(), Authority: auth.Allowed},
	}
	f.s.Isolated = auth.Allowed
	f.s.Guarded = auth.Blocked
	f.pass(t, writer, base.Blocked)
	f.pass(t, f.b.Setup, base.Pending)
	f.pass(t, f.b.Setup, base.Pending)
	f.pass(t, f.b.Setup, base.Blocked)
	if len(f.writes) != 2 {
		t.Fatal("unprotected delegation")
	}
	f.s.Guarded = auth.Allowed
	f.end = now
	f.pass(t, f.b.Setup, base.Blocked)
	f.end = now.Add(time.Minute)
	f.pass(t, f.b.Setup, base.Pending)
	f.pass(t, f.b.Setup, base.Pending)
	f.pass(t, writer, base.Converged)
	if len(f.writes) != 4 {
		t.Fatal("setup did not converge")
	}
}

func TestRefuse(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*fixture)
		want base.State
	}{
		{"no enforcement", func(f *fixture) { f.s.Guarded = auth.Unknown }, base.Unknown},
		{"shared credentials", func(f *fixture) { f.s.Protected = auth.Blocked }, base.Blocked},
		{"stale assignment", func(f *fixture) { f.s.Requests[0].Evidence.Facts[2].Current = nil }, base.Unknown},
		{"name reuse", func(f *fixture) { f.s.Requests[0].Release = "changed" }, base.Blocked},
		{"API replacement", func(f *fixture) { f.s.Requests[0].APIAssignment = "api-10" }, base.Unknown},
		{"different time", func(f *fixture) { f.s.Time.Latest = now.Add(time.Hour) }, base.Unknown},
		{"self", func(f *fixture) { f.s.Requests[0].AccountUID = f.b.Writer.UID }, base.Blocked},
		{"incomplete power", func(f *fixture) { f.s.Requests[0].Data = auth.Blocked }, base.Blocked},
		{"expiry", func(f *fixture) { f.s.Requests[0].Evidence.Children[0].Until = "2030-01-01T00:01:00Z" }, base.Blocked},
		{"terminating", func(f *fixture) { f.s.Terminating = true }, base.Blocked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			tc.edit(f)
			f.pass(t, f.b.Writer.identity(), tc.want)
			if len(f.writes) != 0 {
				t.Fatal("unsafe change")
			}
		})
	}
}
