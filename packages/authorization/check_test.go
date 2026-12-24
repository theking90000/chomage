package authorization

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/theking90000/chomage/packages/cryptography"
)

var (
	now    = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	clock  = Window{now, now}
	read   = Capability{"resource.example/list", map[string]string{"ref": "reports"}}
	direct = Source{Publisher: "owner"}
)

func document(t *testing.T, v any) Document {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return Document{Publisher: "owner", Bytes: raw}
}

func roots(t *testing.T, grants ...Root) *Policy {
	t.Helper()
	p, err := direct.VerifyPolicy(t.Context(), "home", document(t, ApprovalSet{"home", "owner", 1, grants}))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func observation(subject Endpoint, relation string, object Endpoint) Observation {
	inputs := map[string]string{"assignment": "2"}
	return Observation{"verifier", Relationship{subject, relation, object}, Status{"Present", inputs, "2030-01-01T00:01:00Z"}, inputs}
}

func tree(t *testing.T) Evidence {
	root := Root{"root", Grant{Subject: "first", Delegate: true, Require: []Requirement{
		{"verifier", "holder", "example/leader", Object{Ref: "team"}},
		{"verifier", "issuer", "example/issuer", Object{Ref: "team"}},
		{"verifier", "capability", "example/family", Object{Ref: "reads"}},
		{"verifier", "recipient", "example/assigned", Object{Term: "capability"}},
	}}}
	ref := func(s string) Endpoint { return Endpoint{Ref: s} }
	c := Endpoint{Capability: &read}
	return Evidence{
		Scope: "home", Policy: roots(t, root), Time: clock, Mandatory: Allowed, Complete: true,
		Intent: &Intent{Recipient: "reader", Capability: read, Assignment: "a", RequestAssignment: "a"},
		Children: []Issued{
			{"middle", "first", Child{"root", Grant{Subject: "second", Delegate: true}}},
			{"leaf", "second", Child{"middle", Grant{Subject: "reader", Use: true, Capability: &read}}},
		},
		Facts: []Observation{
			observation(ref("first"), "example/leader", ref("team")),
			observation(ref("first"), "example/issuer", ref("team")),
			observation(ref("second"), "example/issuer", ref("team")),
			observation(c, "example/family", ref("reads")),
			observation(ref("reader"), "example/assigned", c),
		},
	}
}

func TestDelegation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Evidence)
		want   Verdict
	}{
		{"chain", func(e *Evidence) {}, Allowed},
		{"use only", func(e *Evidence) { e.Children[0].Use = true; e.Children[0].Delegate = false }, Blocked},
		{"wrong issuer", func(e *Evidence) { e.Children[0].Issuer = "other" }, Blocked},
		{"cycle", func(e *Evidence) { e.Children[0].Parent = "middle" }, Blocked},
		{"missing parent", func(e *Evidence) { e.Children = e.Children[1:] }, Unknown},
		{"revoked", func(e *Evidence) { e.Withdrawn = map[string]bool{"middle": true} }, Blocked},
		{"replacement", func(e *Evidence) { e.Children[0].ID = "new" }, Unknown},
		{"new assignment", func(e *Evidence) { e.Intent.Assignment = "b" }, Blocked},
		{"other recipient", func(e *Evidence) { e.Facts[4].Subject.Ref = "first" }, Unknown},
		{"missing sender", func(e *Evidence) { e.Facts[2].State = "Absent" }, Blocked},
		{"foreign source", func(e *Evidence) { e.Facts[4].By = "self" }, Unknown},
		{"no splicing", func(e *Evidence) {
			e.Children[0].Capability = &Capability{read.Action, map[string]string{"ref": "other"}}
		}, Blocked},
		{"partial inventory", func(e *Evidence) { e.Complete = false; e.Children = nil }, Unknown},
		{"missing evidence", func(e *Evidence) { e.Facts = nil }, Unknown},
		{"conflicting", func(e *Evidence) { e.Facts = append(e.Facts, e.Facts[0]) }, Unknown},
		{"expired evidence", func(e *Evidence) { e.Facts[2].ValidUntil = now.Format(time.RFC3339) }, Unknown},
		{"stale negative", func(e *Evidence) {
			e.Facts[2].State = "Absent"
			e.Facts[2].Current = map[string]string{"assignment": "3"}
		}, Unknown},
		{"expired grant", func(e *Evidence) { e.Children[0].Until = now.Format(time.RFC3339) }, Blocked},
		{"missing and false", func(e *Evidence) { e.Facts = e.Facts[1:]; e.Facts[1].State = "Absent" }, Blocked},
		{"complete alternative", func(e *Evidence) {
			e.Children = append(e.Children, Issued{"a", "x", Child{"missing", Grant{Subject: "reader", Use: true}}})
		}, Allowed},
		{"safety", func(e *Evidence) { e.Mandatory = Blocked }, Blocked},
		{"missing authority", func(e *Evidence) { e.Policy = nil }, Unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := tree(t)
			tc.change(&e)
			d := Check("reader", read, e)
			if d.Verdict != tc.want || (d.Verdict == Allowed && !slices.Equal(d.Path, []string{"leaf", "middle", "root"})) {
				t.Fatal(d)
			}
		})
	}
}

func TestIssue(t *testing.T) {
	e := tree(t)
	if CanIssue("first", e.Children[0].Child, e) != Allowed || CanIssue("second", e.Children[1].Child, e) != Allowed {
		t.Fatal("delegate-only issuance failed")
	}
	if CanIssue("reader", Child{"leaf", Grant{Subject: "other", Use: true}}, e) != Blocked {
		t.Fatal("use cannot delegate")
	}
	if CanIssue("second", Child{"middle", Grant{Subject: "first", Use: true}}, e) != Blocked {
		t.Fatal("repeated principal")
	}
	e.Facts[2].State = "Absent"
	if CanIssue("second", e.Children[1].Child, e) != Blocked {
		t.Fatal("unauthorized sender")
	}
}

func TestDeepChain(t *testing.T) {
	e := tree(t)
	e.Policy = roots(t, Root{"root", Grant{Subject: "first", Delegate: true, Capability: &read}})
	parent, issuer := "root", "first"
	for i := range 256 {
		id := fmt.Sprintf("node-%d", i)
		e.Children = append(e.Children, Issued{id, issuer, Child{parent, Grant{Subject: id, Delegate: true}}})
		parent, issuer = id, id
	}
	e.Children[0].Parent, e.Children[0].Issuer = parent, issuer
	if Check("reader", read, e).Verdict != Allowed {
		t.Fatal("lost ancestor")
	}
	e.Children[2].Until = now.Format(time.RFC3339)
	if Check("reader", read, e).Verdict != Blocked {
		t.Fatal("skipped expired ancestor")
	}
}

func TestPolicyProfiles(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	set := ApprovalSet{"home", "owner", 1, []Root{}}
	d := document(t, set)
	if _, err := direct.VerifyPolicy(ctx, "home", d); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []Document{{"wrong", d.Bytes}, {"owner", append(slices.Clone(d.Bytes), ' ')}, {"owner", []byte(`{"scope":"home","issuer":"owner","revision":1,"grants":null}`)}} {
		if _, err := direct.VerifyPolicy(ctx, "home", invalid); err == nil {
			t.Fatal("invalid source or body")
		}
	}
	password := rand.Text()
	id, record, err := cryptography.Provision(ctx, cryptography.Approval, "home", password)
	if err != nil {
		t.Fatal(err)
	}
	set.Issuer, err = cryptography.KeyID(id.Pin)
	if err != nil {
		t.Fatal(err)
	}
	signed := Source{SigningPin: id.Pin}
	if _, err = signed.VerifyPolicy(ctx, "home", d); err == nil {
		t.Fatal("unsigned fallback")
	}
	body := document(t, set).Bytes
	err = cryptography.WithSigner(ctx, id, record, password, PolicyType, body, func(s cryptography.Signer) error {
		raw, err := s.Sign(ctx)
		if err != nil {
			return err
		}
		p, err := signed.VerifyPolicy(ctx, "home", Document{Bytes: raw})
		if err != nil || p.Head() != digest(body) {
			t.Fatal("profile mismatch")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRootContinuity(t *testing.T) {
	e := tree(t)
	root, ok := e.Policy.Root("root")
	if !ok {
		t.Fatal("missing root")
	}
	next := ApprovalSet{"home", "owner", 2, []Root{{"root", root}}}
	check := func(want bool) {
		t.Helper()
		p, err := direct.VerifyPolicy(t.Context(), "home", document(t, next))
		if err != nil || e.Policy.successor(p, map[string]bool{"root": true, "retired": true}) != want {
			t.Fatal("root identity")
		}
	}
	check(true)
	next.Grants[0].Require[0].By = "replacement"
	check(false)
	next.Grants[0].ID = "retired"
	check(false)
	next.Grants[0].ID = "new-id"
	check(true)
	e.Policy = roots(t, []Root{}...)
	if Check("reader", read, e).Verdict != Blocked {
		t.Fatal("empty current set cannot grant access")
	}
}
