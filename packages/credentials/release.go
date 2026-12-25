package credentials

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"reflect"

	"github.com/theking90000/chomage/base"
	auth "github.com/theking90000/chomage/packages/authorization"
	crypto "github.com/theking90000/chomage/packages/cryptography"
)

// Sources identifies independently trusted observers for the four mandatory
// relationships. A Grant may impose more restrictions, never fewer.
type Sources struct {
	Selector, Publisher, Assigner, Provider string
}

// Release is assembled by the protected owner from current Resources reads.
// Receiver and Opening are distinct live operations under one current head.
type Release struct {
	Version
	Sources
	Principal, Session, Releaser, Handle string
	Receiver, Opening                    auth.Evidence
}

// The domain adapter resolves complete dependencies independently. Compare
// common inputs only after verifying the exact triple and evidence lifetime.
func (r Release) proof(by, relation string, subject, object auth.Endpoint) (map[string]string, auth.Verdict) {
	fact := auth.Relationship{Subject: subject, Relation: apiVersion + "/" + relation, Object: object}
	v := r.Receiver.Fact(by, fact)
	if v == auth.Allowed {
		for _, o := range r.Receiver.Facts {
			if o.By == by && reflect.DeepEqual(o.Relationship, fact) {
				return o.Inputs, v
			}
		}
	}
	if v == auth.Allowed {
		return nil, auth.Unknown
	}
	return nil, v
}

func (r Release) receive(sealed []byte) auth.Verdict {
	e := r.Receiver
	if !r.valid() || e.Scope != r.Scope || !auth.Identifier(r.Principal) || !auth.Identifier(r.Session) ||
		r.Assigner == r.Principal {
		return auth.Blocked
	}
	c := r.Receive()
	if e.Intent == nil {
		return auth.Unknown
	}
	if e.Intent.Session != r.Session {
		return auth.Blocked
	}
	subject, operation, owner := auth.Endpoint{Ref: r.Principal}, auth.Endpoint{Capability: &c}, auth.Endpoint{Ref: r.Owner}
	selection, selected := r.proof(r.Selector, "selected", operation, owner)
	commit, committed := r.proof(r.Publisher, "committed", operation, owner)
	assignment, assigned := r.proof(r.Assigner, "assigned", subject, operation)
	provider, withinScope := r.proof(r.Provider, "withinScope", subject, operation)
	v := auth.All(selected, committed, assigned, withinScope, auth.Check(r.Principal, c, e).Verdict)
	if v != auth.Allowed {
		return v
	}
	sum := sha256.Sum256(sealed)
	if selection["account"] == "" || selection["credential"] == "" || assignment["assignment"] == "" ||
		commit["custody"] != r.Custody || commit["sealed"] != hex.EncodeToString(sum[:]) ||
		assignment["session"] != r.Session || assignment["assignment"] != provider["assignment"] ||
		assignment["account"] != selection["account"] || provider["sealed"] != commit["sealed"] {
		return auth.Unknown
	}
	for _, field := range []string{"account", "credential"} {
		if selection[field] != commit[field] || commit[field] != provider[field] {
			return auth.Unknown
		}
	}
	return auth.Allowed
}

func (r Release) authorize(sealed []byte) auth.Verdict {
	e := r.Opening
	if e.Scope != r.Scope || !auth.Identifier(r.Handle) || !auth.Identifier(r.Releaser) {
		return auth.Blocked
	}
	if e.Policy == nil || r.Receiver.Policy == nil || e.Policy.Head() != r.Receiver.Policy.Head() ||
		e.Intent == nil || e.Intent.Session == "" || e.Time != r.Receiver.Time {
		return auth.Unknown
	}
	return auth.All(r.receive(sealed), auth.Check(r.Releaser, r.Open(r.Handle), e).Verdict)
}

// Local authorizes both the designated opener and the actual recipient. The
// observable binding and both permissions must still hold at handoff.
func Local(ctx context.Context, o crypto.Opener, observe func(context.Context) (Release, Key, error), use func([]byte) error) (base.Result, error) {
	if observe == nil || use == nil {
		return base.Result{}, errInvalid
	}
	r, k, err := observe(ctx)
	if err != nil {
		return base.Result{}, errAccess
	}
	raw, err := k.message(r.Version)
	if err != nil {
		return base.Result{}, err
	}
	if v := r.authorize(raw); v != auth.Allowed {
		return outcome(v), nil
	}
	material, err := o.Open(ctx, r.Binding(), raw)
	if err == crypto.ErrLocked {
		return base.Result{State: base.Blocked, Message: "unlock the assigned opener"}, nil
	}
	if err != nil {
		return base.Result{}, err
	}
	defer clear(material)
	fresh, current, err := observe(ctx)
	if err != nil {
		return base.Result{}, errAccess
	}
	if current != k || !r.same(fresh) {
		return base.Result{Message: "release assignment changed"}, nil
	}
	if v := fresh.authorize(raw); v != auth.Allowed {
		return outcome(v), nil
	}
	if err = ctx.Err(); err != nil {
		return base.Result{}, err
	}
	if use(material) != nil {
		return base.Result{}, errUse
	}
	return base.Result{State: base.Converged}, ctx.Err()
}

func (r Release) same(other Release) bool {
	if r.Version != other.Version || r.Sources != other.Sources || r.Principal != other.Principal ||
		r.Session != other.Session || r.Releaser != other.Releaser || r.Handle != other.Handle {
		return false
	}
	// A replacement can qualify independently but cannot inherit an open request.
	c := r.Receive()
	p, op := auth.Endpoint{Ref: r.Principal}, auth.Endpoint{Capability: &c}
	old, _ := r.proof(r.Assigner, "assigned", p, op)
	current, _ := other.proof(r.Assigner, "assigned", p, op)
	return old != nil && maps.Equal(old, current)
}
