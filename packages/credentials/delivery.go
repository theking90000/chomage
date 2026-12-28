package credentials

import (
	"context"
	"encoding/base64"
	"errors"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	crypto "github.com/theking90000/chomage/packages/cryptography"
)

// Custodian runs under one protected opening assignment. The handle is
// provisioned independently and is never part of a serialized environment.
type Custodian struct {
	Collection
	Principal, Handle string
	Opener            crypto.Opener
}

func (c Custodian) Reconcile(ctx context.Context) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	if !validID(c.Principal) || !validID(c.Handle) {
		return base.Result{}, errInvalid
	}
	api, err := c.client(ctx)
	if err != nil {
		return failure(ctx, err)
	}
	// Only names drive observation. Never treat a partial or empty list as
	// withdrawal. Fetch each request afresh under its authenticated identity.
	var results []base.Result
	var errs []error
	opts := metav1.ListOptions{Limit: 64}
	for {
		page, err := api.List(ctx, opts)
		if err != nil {
			return failure(ctx, errAccess)
		}
		for i := range page.Items {
			if err := ctx.Err(); err != nil {
				return base.Result{}, err
			}
			result, err := c.reconcile(ctx, api, page.Items[i].GetName())
			if err != nil {
				errs = append(errs, err)
			} else {
				results = append(results, result)
			}
		}
		if page.GetContinue() == "" {
			break
		}
		if opts.Continue == page.GetContinue() {
			return base.Result{}, errAccess
		}
		opts.Continue = page.GetContinue()
	}
	return compose.Merge(results...), errors.Join(errs...)
}

func (c Custodian) reconcile(ctx context.Context, api dynamic.ResourceInterface, name string) (base.Result, error) {
	d, err := c.fetch(ctx, api, name)
	if err != nil {
		return failure(ctx, err)
	}
	if d == nil || d.Releaser != c.Principal {
		return base.Result{State: base.Converged}, nil
	}
	if err := d.active(); err != nil {
		if err == errExpired {
			return c.remove(ctx, api, d)
		}
		return failure(ctx, err)
	}
	if d.sealed != "" {
		return base.Result{State: base.Converged}, nil
	}
	r, k, raw, err := c.release(ctx, d.Assignment)
	if err != nil {
		return failure(ctx, err)
	}
	if r.Handle != c.Handle {
		return base.Result{State: base.Blocked, Message: "delivery requires a different opening handle"}, nil
	}
	data, err := c.Opener.Open(ctx, r.Binding(), raw)
	if err != nil {
		return failure(ctx, err)
	}
	response, err := crypto.Seal(ctx, d.binding(r.Version), data, d.RecipientKey)
	clear(data)
	if err != nil {
		return failure(ctx, err)
	}

	// Publication itself is disclosure. Re-establish both permissions and
	// compare every immutable input before the single conditional status write.
	api, err = c.client(ctx)
	if err != nil {
		return failure(ctx, err)
	}
	fresh, err := c.fetch(ctx, api, name)
	if err != nil {
		return failure(ctx, err)
	}
	if !d.same(fresh) {
		return failure(ctx, errInvalid)
	}
	if fresh.sealed != "" {
		return base.Result{State: base.Converged}, nil
	}
	if fresh.object.GetResourceVersion() != d.object.GetResourceVersion() {
		return failure(ctx, errInvalid)
	}
	if err := fresh.active(); err != nil {
		return failure(ctx, err)
	}
	next, record, _, err := c.release(ctx, fresh.Assignment)
	if err != nil {
		return failure(ctx, err)
	}
	if !r.same(next) || record != k {
		return failure(ctx, errInvalid)
	}
	fresh.object.Object["status"] = map[string]any{"sealed": base64.StdEncoding.EncodeToString(response)}
	if err = ctx.Err(); err != nil {
		return base.Result{}, err
	}
	_, writeErr := api.UpdateStatus(ctx, fresh.object, metav1.UpdateOptions{FieldValidation: "Strict"})
	winner, err := c.fetch(ctx, api, name)
	if err != nil {
		return failure(ctx, err)
	}
	if !d.same(winner) || winner.sealed == "" {
		if writeErr != nil && !apierrors.IsConflict(writeErr) {
			return failure(ctx, errAccess)
		}
		return base.Result{Message: "possible disclosure, verify original delivery"}, nil
	}
	return base.Result{State: base.Pending}, nil
}

func (d *delivery) same(other *delivery) bool {
	return other != nil && d.Request == other.Request && d.Principal == other.Principal &&
		d.Session == other.Session && d.Releaser == other.Releaser && d.Until.Equal(other.Until)
}

// Recipient belongs to one running process. Accept takes a temporary view,
// verifies adoption locally and copies only what the consumer must retain.
// The consumer rechecks entitlement on use and clears retired material.
type Recipient struct {
	life       context.Context
	collection Collection
	version    Version
	assignment Assignment
	opener     crypto.Opener
	accept     func([]byte) error
	accepted   bool
}

// NewRecipient fixes the verified selection, session and producer before
// creating any public request. life bounds this session across rounds.
func NewRecipient(life context.Context, c Collection, v Version, principal, session, releaser string, accept func([]byte) error) (*Recipient, error) {
	if !v.valid() || c.Scope != v.Scope || !validID(principal) || !validID(session) || !validID(releaser) || accept == nil {
		return nil, errInvalid
	}
	a := Assignment{Principal: principal, Session: session, Releaser: releaser}
	a.Scope, a.Key = v.Scope, v.Name
	known := a.binding(v)
	delete(known.Context, "request")
	delete(known.Context, "recipientKey")
	o, pin, err := crypto.NewSession(life, known)
	if err != nil {
		return nil, err
	}
	a.RecipientKey, a.Name = pin, requestName(pin)
	return &Recipient{life: life, collection: c, version: v, assignment: a, opener: o, accept: accept}, nil
}

func (r *Recipient) Close() { r.opener.Close(); r.accept = nil }

func (r *Recipient) matches(d *delivery) bool {
	a := r.assignment
	return d != nil && a.Scope == d.Scope && a.Key == d.Key && a.Name == d.Name && a.RecipientKey == d.RecipientKey &&
		a.Principal == d.Principal && a.Session == d.Session && a.Releaser == d.Releaser &&
		(a.ID == "" || (a.Request == d.Request && a.Until.Equal(d.Until)))
}

func (r *Recipient) Reconcile(ctx context.Context) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	if r.accepted {
		return base.Result{State: base.Converged}, nil
	}
	if r.accept == nil || r.life == nil || r.life.Err() != nil {
		r.Close()
		return base.Result{State: base.Blocked, Message: "delivery does not match the active session"}, nil
	}
	c, a := r.collection, r.assignment
	api, err := c.client(ctx)
	if err != nil {
		return failure(ctx, err)
	}
	d, err := c.fetch(ctx, api, a.Name)
	if err != nil {
		return failure(ctx, err)
	}
	created := false
	if d == nil && a.ID == "" {
		obj := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": apiVersion, "kind": "Delivery",
			"spec": map[string]any{"key": a.Key, "recipientKey": a.RecipientKey},
		}}
		obj.SetName(a.Name)
		obj.SetNamespace(c.Namespace)
		if err = ctx.Err(); err != nil {
			return base.Result{}, err
		}
		if r.life.Err() != nil {
			r.Close()
			return base.Result{State: base.Blocked, Message: "delivery does not match the active session"}, nil
		}
		out, writeErr := api.Create(ctx, obj, metav1.CreateOptions{FieldValidation: "Strict"})
		d, err = c.fetch(ctx, api, a.Name)
		if err != nil {
			return failure(ctx, err)
		}
		if d == nil {
			return failure(ctx, errAccess)
		}
		if writeErr == nil && out.GetUID() != d.object.GetUID() {
			r.Close()
			return base.Result{State: base.Blocked, Message: "delivery does not match the active session"}, nil
		}
		created = true
	}
	if !r.matches(d) {
		r.Close()
		return base.Result{State: base.Blocked, Message: "delivery replaced or withdrawn"}, nil
	}
	if err := d.active(); err != nil {
		if err == errExpired {
			r.Close()
		}
		return failure(ctx, err)
	}
	if a.ID == "" {
		if err = r.opener.Bind(d.binding(r.version)); err != nil {
			return failure(ctx, err)
		}
		r.assignment = d.Assignment
	}
	if created {
		return base.Result{State: base.Pending}, nil
	}
	if d.sealed == "" {
		return base.Result{State: base.Blocked, Message: "waiting for authorized delivery"}, nil
	}
	release, _, _, err := c.release(ctx, d.Assignment)
	if err != nil {
		return failure(ctx, err)
	}
	if release.Version != r.version {
		return base.Result{State: base.Blocked, Message: "delivery does not match the active session"}, nil
	}
	sealed, err := decode(d.sealed)
	if err != nil {
		return failure(ctx, err)
	}
	data, err := r.opener.Open(ctx, d.binding(r.version), sealed)
	if err != nil {
		return failure(ctx, err)
	}
	defer clear(data)
	defer r.Close()
	// A consumed session cannot retry if assignment or authorization changed
	// during opening. Request a fresh session instead of releasing late bytes.
	fresh, err := c.fetch(ctx, api, a.Name)
	if err != nil {
		return failure(ctx, err)
	}
	if !d.same(fresh) || fresh.sealed != d.sealed {
		return failure(ctx, errInvalid)
	}
	if err := fresh.active(); err != nil {
		return failure(ctx, err)
	}
	latest, _, _, err := c.release(ctx, fresh.Assignment)
	if err != nil {
		return failure(ctx, err)
	}
	if !release.same(latest) {
		return failure(ctx, errInvalid)
	}
	if err = ctx.Err(); err != nil {
		return base.Result{}, err
	}
	if err = r.life.Err(); err != nil {
		return base.Result{}, err
	}
	if r.accept(data) != nil {
		return base.Result{}, errUse
	}
	r.accepted = true
	return base.Result{State: base.Pending}, nil
}

// Withdraw deletes only this exact session with separately authenticated
// cleanup authority. It does not revoke already disclosed material.
func (r *Recipient) Withdraw(ctx context.Context) (base.Result, error) {
	r.Close()
	c, a := r.collection, r.assignment
	api, err := c.client(ctx)
	if err != nil {
		return failure(ctx, err)
	}
	d, err := c.fetch(ctx, api, a.Name)
	if err != nil {
		return failure(ctx, err)
	}
	if d == nil {
		return base.Result{State: base.Converged}, nil
	}
	if !r.matches(d) || a.ID == "" {
		return base.Result{State: base.Blocked, Message: "delivery does not match the active session"}, nil
	}
	return c.remove(ctx, api, d)
}
