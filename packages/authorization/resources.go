package authorization

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/resources"
)

//go:embed crds/*.yaml
var definitions embed.FS

func Definitions() base.Reconciler { return resources.Definitions(definitions) }

// Collection is a trusted assignment of an exclusive publisher. The host
// protects this binding, the API endpoint and all access routes independently.
// Reassignment requires a fresh collection and fencing the old producer.
type Collection struct {
	API                         dynamic.Interface
	Scope, Publisher, Namespace string
	UID                         types.UID
}

var (
	grants        = schema.GroupVersionResource{Group: "authorization.chomage.dev", Version: "v1", Resource: "grants"}
	relationships = schema.GroupVersionResource{Group: "authorization.chomage.dev", Version: "v1", Resource: "relationships"}
	errRead       = errors.New("cannot read protected authorization collection")
)

func (c Collection) client(ctx context.Context, r schema.GroupVersionResource) (dynamic.ResourceInterface, error) {
	if c.API == nil || !Identifier(c.Scope) || !Identifier(c.Publisher) || c.UID == "" || len(validation.IsDNS1123Label(c.Namespace)) != 0 {
		return nil, ErrEvidence
	}
	ns, err := c.API.Resource(schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}).Get(ctx, c.Namespace, metav1.GetOptions{})
	if err != nil {
		return nil, errRead
	}
	if ns.GetName() != c.Namespace || ns.GetUID() != c.UID || ns.GetDeletionTimestamp() != nil {
		return nil, ErrEvidence
	}
	return c.API.Resource(r).Namespace(c.Namespace), nil
}

func (c Collection) owns(o *unstructured.Unstructured, kind string) bool {
	return o.GetAPIVersion() == apiVersion && o.GetKind() == kind && o.GetNamespace() == c.Namespace && o.GetUID() != "" &&
		o.GetName() != "" && o.GetResourceVersion() != "" && o.GetDeletionTimestamp() == nil && len(o.GetOwnerReferences())+len(o.GetFinalizers()) == 0
}

func (c Collection) childID(o *unstructured.Unstructured) string {
	data, _ := json.Marshal([]string{c.Scope, string(c.UID), c.Namespace, o.GetName(), string(o.GetUID())})
	return "child:" + digest(data)
}

func decodeField(o *unstructured.Unstructured, field string, dst any) bool {
	raw, ok := o.Object[field].(map[string]any)
	if !ok || runtime.DefaultUnstructuredConverter.FromUnstructuredWithValidation(raw, dst, true) != nil {
		return false
	}
	expected, err := runtime.DefaultUnstructuredConverter.ToUnstructured(dst)
	return err == nil && reflect.DeepEqual(raw, expected)
}

func (c Collection) list(ctx context.Context, r schema.GroupVersionResource, consume func(*unstructured.Unstructured) error) error {
	api, err := c.client(ctx, r)
	if err != nil {
		return err
	}
	opts := metav1.ListOptions{Limit: 256}
	var revision string
	for count := 0; count < 16384; {
		page, err := api.List(ctx, opts)
		if err != nil {
			return errRead
		}
		if page.GetResourceVersion() == "" || (revision != "" && page.GetResourceVersion() != revision) || count+len(page.Items) > 16384 {
			return ErrEvidence
		}
		revision = page.GetResourceVersion()
		for i := range page.Items {
			if err = consume(&page.Items[i]); err != nil {
				return err
			}
		}
		if page.GetContinue() == "" {
			_, err = c.client(ctx, r)
			return err
		}
		if opts.Continue == page.GetContinue() || len(page.Items) == 0 {
			return ErrEvidence
		}
		count += len(page.Items)
		opts.Continue = page.GetContinue()
	}
	return ErrEvidence
}

// ReadGrants returns a complete collection or no result. Only the owner can
// establish that all relevant collections and alternative paths were included.
func (c Collection) ReadGrants(ctx context.Context) ([]Issued, error) {
	var result []Issued
	err := c.list(ctx, grants, func(o *unstructured.Unstructured) error {
		var spec Child
		if !c.owns(o, "Grant") || !decodeField(o, "spec", &spec) || !Identifier(spec.Parent) || !spec.Grant.valid(false) {
			return ErrEvidence
		}
		result = append(result, Issued{ID: c.childID(o), Issuer: c.Publisher, Child: spec})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ReadFacts resolves the required input revisions from the source contract,
// never from the stored map. It returns unconfirmed facts with nil Current.
func (c Collection) ReadFacts(ctx context.Context, current func(context.Context, Relationship) (map[string]string, error)) ([]Observation, error) {
	var result []Observation
	err := c.list(ctx, relationships, func(o *unstructured.Unstructured) error {
		var r Relationship
		if !c.owns(o, "Relationship") || !decodeField(o, "spec", &r) || !r.valid() {
			return ErrEvidence
		}
		obs := Observation{By: c.Publisher, Relationship: r}
		if _, ok := o.Object["status"]; ok {
			if !decodeField(o, "status", &obs.Status) || !obs.Status.valid() {
				return ErrEvidence
			}
			if obs.State != "Unknown" && current != nil {
				inputs, err := current(ctx, r)
				if err != nil {
					return errRead
				}
				obs.Current = maps.Clone(inputs)
			}
		}
		result = append(result, obs)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (c Collection) read(ctx context.Context, r schema.GroupVersionResource, name string) (dynamic.ResourceInterface, *unstructured.Unstructured, error) {
	if len(validation.IsDNS1123Subdomain(name)) != 0 {
		return nil, nil, ErrEvidence
	}
	api, err := c.client(ctx, r)
	if err != nil {
		return nil, nil, err
	}
	o, err := api.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return api, nil, nil
	}
	if err != nil {
		return nil, nil, errRead
	}
	if o.GetName() != name {
		return nil, nil, ErrEvidence
	}
	return api, o, nil
}

func (c Collection) create(ctx context.Context, api dynamic.ResourceInterface, name, kind string, spec any) (*unstructured.Unstructured, error) {
	raw, err := runtime.DefaultUnstructuredConverter.ToUnstructured(spec)
	if err != nil {
		return nil, ErrEvidence
	}
	o := &unstructured.Unstructured{Object: map[string]any{"apiVersion": apiVersion, "kind": kind, "spec": raw}}
	o.SetName(name)
	o.SetNamespace(c.Namespace)
	created, writeErr := api.Create(ctx, o, metav1.CreateOptions{FieldValidation: "Strict"})
	live, err := api.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, errRead
	}
	if !c.owns(live, kind) || live.GetName() != name || !reflect.DeepEqual(live.Object["spec"], raw) ||
		(writeErr == nil && live.GetUID() != created.GetUID()) {
		return nil, ErrConflict
	}
	return live, nil
}

// GrantPublication reconciles one immutable child for its authenticated issuer.
// The owner refreshes intent and authority in Evidence before each creation.
// Withdrawal requires an independently retained proof for that incarnation.
type GrantPublication struct {
	Collection
	Name       string
	Child      Child
	Evidence   func(context.Context) (Evidence, error)
	WithdrawID string
}

func (p GrantPublication) Reconcile(ctx context.Context) (base.Result, error) {
	api, live, err := p.read(ctx, grants, p.Name)
	if err != nil {
		return base.Result{}, err
	}
	if live != nil {
		var spec Child
		if !p.owns(live, "Grant") || !decodeField(live, "spec", &spec) || !reflect.DeepEqual(spec, p.Child) {
			return base.Result{State: base.Blocked, Message: "grant identity conflict"}, nil
		}
	}
	if p.Evidence == nil {
		return base.Result{Message: "missing transfer evidence"}, nil
	}
	e, err := p.Evidence(ctx)
	if err != nil {
		return base.Result{}, err
	}
	if e.Scope != p.Scope {
		return base.Result{State: base.Blocked, Message: "wrong authority scope"}, nil
	}
	if p.WithdrawID != "" {
		if e.Mandatory == Blocked {
			return base.Result{State: base.Blocked, Message: "grant cleanup denied"}, nil
		}
		if !e.Withdrawn[p.WithdrawID] || e.Mandatory != Allowed {
			return base.Result{Message: "need protected withdrawal and cleanup authority"}, nil
		}
		if live == nil {
			return base.Result{State: base.Converged}, nil
		}
		if p.childID(live) != p.WithdrawID {
			return base.Result{State: base.Blocked, Message: "grant replaced"}, nil
		}
		uid, rv := live.GetUID(), live.GetResourceVersion()
		err = api.Delete(ctx, p.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}})
		if err != nil {
			_, current, readErr := p.read(ctx, grants, p.Name)
			if readErr != nil {
				return base.Result{}, readErr
			}
			if current != nil {
				return base.Result{}, errors.New("grant withdrawal not acknowledged")
			}
		}
		return base.Result{State: base.Pending}, nil
	}
	switch CanIssue(p.Publisher, p.Child, e) {
	case Blocked:
		return base.Result{State: base.Blocked, Message: "transfer outside delegation"}, nil
	case Unknown:
		return base.Result{Message: "need current delegation evidence"}, nil
	}
	if live != nil {
		return base.Result{State: base.Converged}, nil
	}
	if _, err = p.create(ctx, api, p.Name, "Grant", &p.Child); err != nil {
		return base.Result{}, err
	}
	return base.Result{State: base.Pending}, nil
}

// FactPublication lets the relationship owner derive status afresh. Observe
// verifies input completeness and caps validity by all dependencies.
type FactPublication struct {
	Collection
	Name         string
	Relationship Relationship
	Observe      func(context.Context) (Status, Window, error)
	RenewBefore  time.Duration
}

func (p FactPublication) Reconcile(ctx context.Context) (base.Result, error) {
	if !p.Relationship.valid() || p.Observe == nil || p.RenewBefore < 0 {
		return base.Result{}, ErrEvidence
	}
	api, live, err := p.read(ctx, relationships, p.Name)
	if err != nil {
		return base.Result{}, err
	}
	var spec Relationship
	if live != nil && (!p.owns(live, "Relationship") || !decodeField(live, "spec", &spec) || !reflect.DeepEqual(spec, p.Relationship)) {
		return base.Result{State: base.Blocked, Message: "relationship identity conflict"}, nil
	}
	want, w, err := p.Observe(ctx)
	if err != nil {
		return base.Result{}, err
	}
	until, _ := instant(want.ValidUntil)
	if !want.valid() {
		return base.Result{}, ErrEvidence
	}
	if want.State != "Unknown" && w.Before(until) != Allowed {
		want = Status{State: "Unknown"}
	}
	if live == nil {
		if _, err = p.create(ctx, api, p.Name, "Relationship", &p.Relationship); err != nil {
			return base.Result{}, err
		}
		return base.Result{State: base.Pending}, nil
	}
	var old Status
	if _, ok := live.Object["status"]; ok {
		if !decodeField(live, "status", &old) || !old.valid() {
			return base.Result{}, ErrEvidence
		}
		end, _ := instant(old.ValidUntil)
		if reflect.DeepEqual(want, old) || (old.State == want.State && maps.Equal(old.Inputs, want.Inputs) && !end.After(until) && w.Latest.Add(p.RenewBefore).Before(end)) {
			if want.State == "Unknown" {
				return base.Result{Message: "relationship uncertain"}, nil
			}
			return base.Result{State: base.Converged}, nil
		}
	}
	raw, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&want)
	if err != nil {
		return base.Result{}, ErrEvidence
	}
	live.Object["status"] = raw
	_, err = api.UpdateStatus(ctx, live, metav1.UpdateOptions{FieldValidation: "Strict"})
	if err != nil {
		_, actual, readErr := p.read(ctx, relationships, p.Name)
		if readErr != nil || actual == nil || actual.GetUID() != live.GetUID() || !reflect.DeepEqual(actual.Object["status"], raw) {
			return base.Result{}, errRead
		}
	}
	return base.Result{State: base.Pending}, nil
}
