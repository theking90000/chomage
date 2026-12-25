package rbac

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"
	typed "k8s.io/client-go/kubernetes/typed/rbac/v1"

	"github.com/theking90000/chomage/base"
	auth "github.com/theking90000/chomage/packages/authorization"
	"github.com/theking90000/chomage/packages/resources"
)

type Identity struct{ Username, UID string }

// Boundary is pinned outside the writer. Use distinct clients and observations
// for the writer and guard. One instance covers one namespace incarnation.
type Boundary struct {
	Cluster, Scope, Namespace, NamespaceUID string
	Writer, Guard                           Account
	Setup                                   Identity
	Reserved                                []string
	API                                     typed.RbacV1Interface
	Observe                                 func(context.Context, resources.Environment) (Snapshot, error)
	Mandate                                 func(context.Context, Change) (auth.Verdict, time.Time, error)
}

// Snapshot comes from independent owners. Protected covers target and namespace
// identity, reservation history, workload isolation and absence of GC dependents.
// Guarded requires verified fail-closed coverage on every serving path. Isolated
// permits only protected prerequisites while other writers are independently fenced.
type Snapshot struct {
	Time                         auth.Window
	Protected, Guarded, Isolated auth.Verdict
	Terminating                  bool
	Infrastructure               []Infrastructure
	Requests                     []Request
	Withdrawals                  []Withdrawal
}

// Withdrawal is authoritative for the exact incarnation. A shared end (for
// example a retired API assignment) invalidates all dependent paths, even if
// other observations are unavailable. Otherwise require exhaustive proof.
type Withdrawal struct {
	Right
	SharedEnd, AllPaths bool
}

// Request is resolved by the assignment owners through Resources. Data is
// independent approval of the entire native power, including all versions,
// indirect effects and the complete concurrent ceiling for the verified code.
// Bound names the fixed incarnation or approved family. Assigned connects
// this exact principal and operation. Both are selected by trusted sources.
type Request struct {
	Right
	Publisher       string
	Bound, Assigned auth.Requirement
	Data            auth.Verdict
	Evidence        auth.Evidence
}

// Change is the exact difference a separately authenticated actor must be
// authorized to apply. Mandate verifies native permissions and an independent
// current mandate for this actor, target, objects, operation and deadline.
type Change struct {
	Actor                           Identity
	Namespace, Name, Resource, Verb string
	UID, Version                    string
	Right                           *Right
	Infrastructure                  *Infrastructure
}

func (b Boundary) valid() bool {
	if !auth.Identifier(b.Cluster) || !auth.Identifier(b.Scope) || !auth.Identifier(b.NamespaceUID) ||
		len(validation.IsDNS1123Label(b.Namespace)) != 0 || !b.Writer.valid() || !b.Guard.valid() ||
		b.Writer.Namespace == b.Namespace || b.Guard.Namespace == b.Namespace || b.API == nil || b.Observe == nil || b.Mandate == nil {
		return false
	}
	w, g := b.Writer.identity(), b.Guard.identity()
	if w.Username == g.Username || w.UID == g.UID || !auth.Identifier(b.Setup.Username) || !auth.Identifier(b.Setup.UID) ||
		b.Setup.Username == w.Username || b.Setup.Username == g.Username || b.Setup.UID == w.UID || b.Setup.UID == g.UID {
		return false
	}
	for _, name := range b.Reserved {
		if strings.HasPrefix(name, prefix) || len(validation.IsDNS1123Subdomain(name)) != 0 {
			return false
		}
	}
	return true
}

func (b Boundary) reserved(name string) bool {
	return name == writerRole || strings.HasPrefix(name, prefix) || slices.Contains(b.Reserved, name)
}

func (b Boundary) contains(r Right) bool {
	t := r.Capability.Target
	return t.Cluster == b.Cluster && t.Namespace == b.Namespace && r.NamespaceUID == b.NamespaceUID
}

func (b Boundary) eligible(r Request) auth.Verdict {
	e := r.Evidence
	if !b.contains(r.Right) || e.Scope != b.Scope || !auth.Identifier(r.Publisher) {
		return auth.Blocked
	}
	account := Account{r.AccountNamespace, r.AccountName, r.AccountUID}.identity()
	for _, control := range []Identity{b.Writer.identity(), b.Guard.identity(), b.Setup} {
		if account.Username == control.Username || account.UID == control.UID || r.Principal == control.Username {
			return auth.Blocked
		}
	}
	if e.Intent == nil {
		return auth.Unknown
	}
	if e.Intent.Session != "" || e.Intent.Assignment != r.Release || e.Intent.RequestAssignment != r.Release {
		return auth.Blocked
	}
	c := r.Capability.exact()
	p, op := auth.Endpoint{Ref: r.Principal}, auth.Endpoint{Capability: &c}
	requested := e.Fact(r.Publisher, auth.Relationship{Subject: p, Relation: actionPrefix + "requests", Object: op})
	if r.Assigned.Subject != "recipient" || r.Assigned.Object.Term != "capability" || r.Assigned.Object.Ref != "" ||
		r.Bound.Subject != "capability" || r.Bound.Object.Term != "" || !auth.Identifier(r.Bound.Object.Ref) {
		return auth.Blocked
	}
	assignment := e.Fact(r.Assigned.By, auth.Relationship{Subject: p, Relation: r.Assigned.Relation, Object: op})
	// The authenticated assignment must cover this API incarnation. The
	// verifier checks the complete ceiling and the associated release.
	if assignment == auth.Allowed && !slices.ContainsFunc(e.Facts, func(o auth.Observation) bool {
		return o.By == r.Assigned.By && o.Relation == r.Assigned.Relation && o.Subject.Ref == r.Principal &&
			o.Object.Capability != nil && o.Object.Capability.Equal(c) && o.Inputs[r.APIAssignment] != ""
	}) {
		return auth.Unknown
	}
	bound := e.Fact(r.Bound.By, auth.Relationship{Subject: op, Relation: r.Bound.Relation, Object: auth.Endpoint{Ref: r.Bound.Object.Ref}})
	e.Mandatory = auth.All(e.Mandatory, r.Data, requested, assignment, bound)
	// Native rights never expire. Exclude time-limited paths and unbound
	// roots locally without modifying or combining the underlying grants.
	e.Withdrawn = maps.Clone(e.Withdrawn)
	if e.Withdrawn == nil {
		e.Withdrawn = map[string]bool{}
	}
	for _, g := range e.Children {
		if g.Until != "" {
			e.Withdrawn[g.ID] = true
		}
	}
	// Each unsuccessful witness excludes a different root. Check can
	// therefore finish after at most the number of roots plus one call.
	for {
		d := auth.Check(r.Principal, c, e)
		if d.Verdict != auth.Allowed {
			return d.Verdict
		}
		id := d.Path[len(d.Path)-1]
		root, ok := e.Policy.Root(id)
		if !ok {
			return auth.Unknown
		}
		if root.Until == "" && slices.Contains(root.Require, r.Bound) && slices.Contains(root.Require, r.Assigned) {
			return auth.Allowed
		}
		e.Withdrawn[id] = true
	}
}

type intent struct {
	pair
	right          *Right
	infrastructure *Infrastructure
	verdict        auth.Verdict
	retire         bool
}

type inventory struct {
	desired map[string]intent
	reports []base.Result
}

func result(v auth.Verdict, message string) base.Result {
	switch v {
	case auth.Allowed:
		return base.Result{State: base.Converged}
	case auth.Blocked:
		return base.Result{State: base.Blocked, Message: message}
	default:
		return base.Result{State: base.Unknown, Message: message}
	}
}

func (b Boundary) derive(s Snapshot) inventory {
	out := inventory{desired: map[string]intent{}}
	for _, i := range s.Infrastructure {
		pair, ok := i.compile(b)
		if !ok || !b.reserved(i.Name) {
			out.reports = append(out.reports, result(auth.Blocked, "invalid infrastructure declaration"))
			continue
		}
		if _, duplicate := out.desired[i.Name]; duplicate {
			out.desired[i.Name] = intent{verdict: auth.Blocked}
			out.reports = append(out.reports, result(auth.Blocked, "conflicting infrastructure declarations"))
			continue
		}
		out.desired[i.Name] = intent{pair: pair, infrastructure: &i, verdict: i.Authority, retire: i.Retire}
	}
	for _, r := range s.Requests {
		p, ok := r.Right.compile()
		if !ok || !b.contains(r.Right) {
			out.reports = append(out.reports, result(auth.Blocked, "operation has no exact native projection"))
			continue
		}
		v := auth.Unknown
		if r.Evidence.Time == s.Time {
			v = b.eligible(r)
		}
		if v != auth.Allowed {
			out.reports = append(out.reports, result(v, "need a qualified assignment and complete grant"))
		}
		name := p.role.Name
		if old, ok := out.desired[name]; ok {
			if old.right == nil || *old.right != r.Right {
				out.desired[name] = intent{verdict: auth.Blocked}
				continue
			}
			if old.verdict == auth.Allowed || (old.verdict == auth.Unknown && v == auth.Blocked) {
				continue
			}
		}
		out.desired[name] = intent{pair: p, right: &r.Right, verdict: v}
	}
	for _, withdrawal := range s.Withdrawals {
		p, ok := withdrawal.Right.compile()
		if !ok || !b.contains(withdrawal.Right) || (!withdrawal.SharedEnd && !withdrawal.AllPaths) {
			continue
		}
		name := p.role.Name
		if old, exists := out.desired[name]; exists {
			if old.right == nil || *old.right != withdrawal.Right {
				out.desired[name] = intent{verdict: auth.Blocked}
				continue
			}
			if old.retire {
				continue
			}
			if old.verdict == auth.Allowed {
				if withdrawal.SharedEnd {
					out.desired[name] = intent{verdict: auth.Blocked}
				}
				continue
			}
			if !withdrawal.SharedEnd && old.verdict == auth.Unknown {
				continue
			}
		}
		out.desired[name] = intent{pair: p, right: &withdrawal.Right, verdict: auth.Allowed, retire: true}
	}
	return out
}

func (b Boundary) permit(ctx context.Context, s Snapshot, change Change) (auth.Verdict, error) {
	if !s.Time.Valid() {
		return auth.Unknown, nil
	}
	if s.Protected != auth.Allowed {
		return s.Protected, nil
	}
	if s.Terminating && change.Verb == "create" {
		return auth.Blocked, nil
	}
	if change.Infrastructure != nil {
		if change.Actor != b.Setup {
			return auth.Blocked, nil
		}
		if s.Guarded != auth.Allowed {
			if s.Isolated != auth.Allowed || (change.Name == writerRole && change.Verb == "create") {
				return auth.Blocked, nil
			}
		}
	} else {
		if s.Guarded != auth.Allowed {
			return s.Guarded, nil
		}
		if change.Actor != b.Writer.identity() && !(change.Actor == b.Setup && change.Verb == "delete") {
			return auth.Blocked, nil
		}
	}
	v, end, err := b.Mandate(ctx, change)
	if err != nil {
		return auth.Unknown, err
	}
	if change.Actor == b.Setup || !end.IsZero() {
		v = auth.All(v, s.Time.Before(end))
	}
	return v, nil
}
