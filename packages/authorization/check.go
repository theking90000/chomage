// Package authorization evaluates one exact operation against a protected snapshot.
// The enforcing owner authenticates the inputs and rechecks them before acting.
package authorization

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"
)

type Verdict uint8

const (
	Unknown Verdict = iota
	Blocked
	Allowed
)

// All combines mandatory checks. A proven negative dominates missing evidence.
func All(checks ...Verdict) Verdict {
	result := Allowed
	for _, c := range checks {
		if c == Blocked {
			return Blocked
		}
		if c != Allowed {
			result = Unknown
		}
	}
	return result
}

type Decision struct {
	Verdict Verdict
	Reason  string
	Path    []string // leaf through root, for explanation only
}

type Window struct{ Earliest, Latest time.Time }

func (w Window) Valid() bool { return !w.Earliest.IsZero() && !w.Latest.Before(w.Earliest) }
func (w Window) Before(end time.Time) Verdict {
	if !w.Valid() || end.IsZero() {
		return Unknown
	}
	if !w.Earliest.Before(end) {
		return Blocked
	}
	if !w.Latest.Before(end) {
		return Unknown
	}
	return Allowed
}

func instant(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, s)
	return t, err == nil && len(s) == 20 && t.UTC().Format(time.RFC3339) == s
}

func Identifier(s string) bool {
	if len(s) == 0 || len(s) > 256 {
		return false
	}
	for i := range len(s) {
		if s[i] < 33 || s[i] > 126 || s[i] == '*' {
			return false
		}
	}
	return true
}
func qualified(s string) bool {
	owner, name, ok := strings.Cut(s, "/")
	return ok && owner != "" && name != "" && Identifier(s)
}
func fields(m map[string]string, max int) bool {
	if len(m) == 0 || len(m) > max {
		return false
	}
	for k, v := range m {
		if !Identifier(k) || !Identifier(v) {
			return false
		}
	}
	return true
}

type Capability struct {
	Action string            `json:"action"`
	Target map[string]string `json:"target"`
}

func (c Capability) Valid() bool { return qualified(c.Action) && fields(c.Target, 32) }
func (c Capability) Equal(other Capability) bool {
	return c.Action == other.Action && maps.Equal(c.Target, other.Target)
}

type Endpoint struct {
	Ref        string      `json:"ref,omitempty"`
	Capability *Capability `json:"capability,omitempty"`
}

func (e Endpoint) valid() bool {
	if e.Capability != nil {
		return e.Ref == "" && e.Capability.Valid()
	}
	return Identifier(e.Ref)
}

type Relationship struct {
	Subject  Endpoint `json:"subject"`
	Relation string   `json:"relation"`
	Object   Endpoint `json:"object"`
}

func (r Relationship) valid() bool {
	return r.Subject.valid() && qualified(r.Relation) && r.Object.valid()
}

type Status struct {
	State      string            `json:"state"`
	Inputs     map[string]string `json:"inputs,omitempty"`
	ValidUntil string            `json:"validUntil,omitempty"`
}

func (s Status) valid() bool {
	switch s.State {
	case "Unknown":
		return s.Inputs == nil && s.ValidUntil == ""
	case "Present", "Absent":
		_, ok := instant(s.ValidUntil)
		return ok && fields(s.Inputs, 64)
	}
	return false
}

// Observation binds the publication to the authenticated producer and independently
// verified complete dependency revisions. Missing Current makes it inconclusive.
type Observation struct {
	By string
	Relationship
	Status
	Current map[string]string
}

type Requirement struct {
	By       string `json:"by"`
	Subject  string `json:"subject"`
	Relation string `json:"relation"`
	Object   Object `json:"object"`
}
type Object struct {
	Ref  string `json:"ref,omitempty"`
	Term string `json:"term,omitempty"`
}

type Grant struct {
	Subject    string        `json:"subject"`
	Use        bool          `json:"use"`
	Delegate   bool          `json:"delegate"`
	Capability *Capability   `json:"capability,omitempty"`
	Require    []Requirement `json:"require,omitempty"`
	Until      string        `json:"until,omitempty"`
}
type Root struct {
	ID string `json:"id"`
	Grant
}
type Child struct {
	Parent string `json:"parent"`
	Grant
}
type Issued struct {
	ID, Issuer string
	Child
}

func (g Grant) valid(root bool) bool {
	if !Identifier(g.Subject) || (!g.Use && !g.Delegate) || len(g.Require) > 32 ||
		(g.Require != nil && len(g.Require) == 0) || (g.Capability != nil && !g.Capability.Valid()) {
		return false
	}
	if _, ok := instant(g.Until); g.Until != "" && !ok {
		return false
	}
	family := false
	for _, r := range g.Require {
		if !Identifier(r.By) || !qualified(r.Relation) {
			return false
		}
		switch r.Subject {
		case "capability":
			family = true
		case "holder", "recipient", "issuer":
			if r.Object.Term == "capability" && r.Object.Ref == "" {
				continue
			}
		default:
			return false
		}
		if r.Object.Term != "" || !Identifier(r.Object.Ref) {
			return false
		}
	}
	return !root || g.Capability != nil || family
}

// Intent is verified by the effect owner. Live use requires a session.
// Projection requires a request tied to the same exclusive assignment.
type Intent struct {
	Recipient         string
	Capability        Capability
	Session           string
	Assignment        string
	RequestAssignment string
}

// Evidence is a single immutable view in one trust scope. Complete concerns
// candidate leaves only. A missing ancestor needs independent withdrawal proof.
type Evidence struct {
	Scope     string
	Policy    *Policy
	Time      Window
	Children  []Issued
	Withdrawn map[string]bool
	Complete  bool
	Facts     []Observation
	Intent    *Intent
	Mandatory Verdict
}

func (e Evidence) intent(p string, c Capability) Verdict {
	i := e.Intent
	if i == nil {
		return Unknown
	}
	if i.Recipient != p || !i.Capability.Equal(c) {
		return Blocked
	}
	if i.Session != "" {
		if !Identifier(i.Session) || i.Assignment != "" || i.RequestAssignment != "" {
			return Blocked
		}
		return Allowed
	}
	if i.Assignment == "" || i.RequestAssignment == "" {
		return Unknown
	}
	if !Identifier(i.Assignment) || i.Assignment != i.RequestAssignment {
		return Blocked
	}
	return Allowed
}

type factKey struct{ by, triple string }

func key(by string, r Relationship) factKey {
	raw, _ := json.Marshal(r)
	return factKey{by, string(raw)}
}

func (o Observation) value(w Window) Verdict {
	until, ok := instant(o.ValidUntil)
	if !ok || !o.Status.valid() || w.Before(until) != Allowed || !maps.Equal(o.Current, o.Inputs) {
		return Unknown
	}
	if o.State == "Present" {
		return Allowed
	}
	return Blocked
}

// Fact requires one current authoritative observation. Expiry is never a negative.
func (e Evidence) Fact(by string, r Relationship) Verdict {
	if !Identifier(by) || !r.valid() {
		return Blocked
	}
	if len(e.Facts) > 16384 {
		return Unknown
	}
	k := key(by, r)
	found := false
	result := Unknown
	for _, o := range e.Facts {
		if o.By != by || !o.Relationship.valid() || key(by, o.Relationship) != k {
			continue
		}
		if found {
			return Unknown
		}
		found = true
		result = o.value(e.Time)
	}
	return result
}

type index struct {
	grants    map[string]Issued
	facts     map[factKey]Verdict
	leaves    []string
	remaining int
}

func (e Evidence) index(p string) (*index, bool) {
	if e.Policy == nil || e.Policy.head == "" || e.Policy.set.Scope != e.Scope || len(e.Children) > 16384 || len(e.Facts) > 16384 {
		return nil, false
	}
	x := &index{grants: map[string]Issued{}, facts: map[factKey]Verdict{}, remaining: 65536}
	for _, r := range e.Policy.set.Grants {
		x.grants[r.ID] = Issued{ID: r.ID, Child: Child{Grant: r.Grant}}
	}
	for _, g := range e.Children {
		if _, duplicate := x.grants[g.ID]; duplicate || !Identifier(g.ID) || !Identifier(g.Parent) ||
			!Identifier(g.Issuer) || !g.Grant.valid(false) {
			return nil, false
		}
		x.grants[g.ID] = g
	}
	for id, g := range x.grants {
		if g.Subject == p && g.Use {
			x.leaves = append(x.leaves, id)
		}
	}
	slices.Sort(x.leaves)
	remainingBytes := 16 << 20
	for _, o := range e.Facts {
		if !Identifier(o.By) || !o.Relationship.valid() {
			return nil, false
		}
		k := key(o.By, o.Relationship)
		remainingBytes -= len(k.triple)
		if remainingBytes < 0 {
			return nil, false
		}
		if _, exists := x.facts[k]; exists {
			x.facts[k] = Unknown
		} else {
			x.facts[k] = o.value(e.Time)
		}
	}
	return x, true
}

func (x *index) require(r Requirement, who string, c *Capability) Verdict {
	if x.remaining <= 0 {
		return Unknown
	}
	x.remaining--
	subject, object := Endpoint{Ref: who}, Endpoint{Ref: r.Object.Ref}
	if r.Subject == "capability" {
		subject = Endpoint{Capability: c}
	}
	if r.Object.Term == "capability" {
		object = Endpoint{Capability: c}
	}
	return x.facts[key(r.By, Relationship{subject, r.Relation, object})]
}

// walk follows exactly one parent at each step. During issuance, an unpinned
// family remains symbolic and final-recipient predicates are deferred to use.
func (x *index) walk(e Evidence, id, p string, c *Capability, issuing bool) (Verdict, []string) {
	visited, subjects := map[string]bool{}, map[string]bool{}
	var path, senders []string
	result := Allowed
	var issuer, limit string
	for {
		if x.remaining <= 0 {
			return Unknown, nil
		}
		x.remaining--
		if visited[id] || e.Withdrawn[id] {
			return Blocked, nil
		}
		g, ok := x.grants[id]
		if !ok {
			return Unknown, nil
		}
		if subjects[g.Subject] || (issuer != "" && (issuer != g.Subject || !g.Delegate)) {
			return Blocked, nil
		}
		visited[id], subjects[g.Subject] = true, true
		path = append(path, id)
		if issuer != "" {
			senders = append(senders, issuer)
		}
		if g.Until != "" {
			if issuing && limit != "" && limit > g.Until {
				return Blocked, nil
			}
			end, _ := instant(g.Until)
			result = All(result, e.Time.Before(end))
			limit = g.Until
		}
		if g.Capability != nil {
			if c != nil && !c.Equal(*g.Capability) {
				return Blocked, nil
			}
			c = g.Capability
		}
		for _, r := range g.Require {
			if issuing && (r.Subject == "recipient" || (c == nil && (r.Subject == "capability" || r.Object.Term != ""))) {
				continue
			}
			switch r.Subject {
			case "issuer":
				for _, sender := range senders {
					result = All(result, x.require(r, sender, c))
					if result == Blocked || x.remaining <= 0 {
						break
					}
				}
			case "recipient":
				result = All(result, x.require(r, p, c))
			default:
				result = All(result, x.require(r, g.Subject, c))
			}
			if result == Blocked {
				return Blocked, nil
			}
			if x.remaining <= 0 {
				return Unknown, nil
			}
		}
		if g.Parent == "" {
			return result, path
		}
		issuer, id = g.Issuer, g.Parent
	}
}

// Check performs no I/O. Only Allowed permits a use. A denial alone never
// establishes withdrawal of a previously projected right.
func Check(recipient string, c Capability, e Evidence) Decision {
	if !Identifier(recipient) || !c.Valid() {
		return Decision{Verdict: Blocked, Reason: "invalid recipient or capability"}
	}
	mandatory := All(e.Mandatory, e.intent(recipient, c))
	if mandatory == Blocked {
		return Decision{Verdict: Blocked, Reason: "intent or mandatory protection failed"}
	}
	if e.Policy != nil && e.Policy.head != "" && e.Policy.set.Scope == e.Scope && len(e.Policy.set.Grants) == 0 {
		return Decision{Verdict: Blocked, Reason: "current authority grants no rights"}
	}
	if !e.Time.Valid() {
		mandatory = Unknown
	}
	x, ok := e.index(recipient)
	if !ok {
		return Decision{Reason: "need current authority and consistent evidence"}
	}
	uncertain := !e.Complete
	for _, id := range x.leaves {
		v, path := x.walk(e, id, recipient, &c, false)
		if v == Allowed {
			if mandatory != Allowed {
				return Decision{Reason: "verify intent and mandatory protections"}
			}
			return Decision{Allowed, "verified grant chain", path}
		}
		uncertain = uncertain || v == Unknown
	}
	if uncertain {
		return Decision{Reason: "need complete grants and current relationship evidence"}
	}
	return Decision{Verdict: Blocked, Reason: "no qualifying grant"}
}

// CanIssue checks a transfer under the authenticated publisher. This checks
// delegation, even when the publisher has no permission to use the capability.
func CanIssue(issuer string, child Child, e Evidence) Verdict {
	if !Identifier(issuer) || !Identifier(child.Parent) || !child.Grant.valid(false) || e.Mandatory == Blocked {
		return Blocked
	}
	x, ok := e.index("")
	if !ok {
		return Unknown
	}
	// Resolve an inherited exact pin before checking capability-dependent conditions.
	c := child.Capability
	seen := map[string]bool{}
	for id := child.Parent; c == nil && id != ""; {
		if seen[id] || e.Withdrawn[id] {
			return Blocked
		}
		seen[id] = true
		if x.remaining <= 0 {
			return Unknown
		}
		x.remaining--
		g, ok := x.grants[id]
		if !ok {
			break
		}
		c, id = g.Capability, g.Parent
	}
	const proposed = "*"
	x.grants[proposed] = Issued{ID: proposed, Issuer: issuer, Child: child}
	v, _ := x.walk(e, proposed, child.Subject, c, true)
	if !e.Time.Valid() {
		return All(v, Unknown)
	}
	return All(v, e.Mandatory)
}
