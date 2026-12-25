package rbac

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"

	v1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/pager"

	"github.com/theking90000/chomage/base"
	auth "github.com/theking90000/chomage/packages/authorization"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/resources"
)

var errObserve = errors.New("cannot establish current RBAC inventory")

type observed struct {
	roles    map[string]*v1.Role
	bindings map[string]*v1.RoleBinding
	refs     map[string][]string
}

func (b Boundary) read(ctx context.Context) (observed, error) {
	state := observed{map[string]*v1.Role{}, map[string]*v1.RoleBinding{}, map[string][]string{}}
	// ListPager restarts an expired continuation with a full most-recent read.
	for _, list := range []pager.ListPageFunc{
		func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
			return b.API.Roles(b.Namespace).List(ctx, o)
		},
		func(ctx context.Context, o metav1.ListOptions) (runtime.Object, error) {
			return b.API.RoleBindings(b.Namespace).List(ctx, o)
		},
	} {
		page, _, err := pager.New(list).List(ctx, metav1.ListOptions{})
		if err != nil {
			return observed{}, errObserve
		}
		err = meta.EachListItem(page, func(item runtime.Object) error {
			m, err := meta.Accessor(item)
			if err != nil || m.GetNamespace() != b.Namespace || m.GetName() == "" || m.GetUID() == "" || m.GetResourceVersion() == "" {
				return errObserve
			}
			name := m.GetName()
			switch o := item.(type) {
			case *v1.Role:
				if state.roles[name] != nil {
					return errObserve
				}
				state.roles[name] = o
			case *v1.RoleBinding:
				if state.bindings[name] != nil {
					return errObserve
				}
				state.bindings[name] = o
				if o.RoleRef.Kind == "Role" {
					state.refs[o.RoleRef.Name] = append(state.refs[o.RoleRef.Name], name)
				}
			default:
				return errObserve
			}
			return nil
		})
		if err != nil {
			return observed{}, errObserve
		}
	}
	return state, nil
}

type difference struct {
	Change
	expected pair
}

func (b Boundary) compare(actor Identity, name string, live observed, want intent) (difference, base.Result) {
	var none difference
	conflict := result(auth.Blocked, "RBAC identity, ownership or reference conflict")
	role, binding := live.roles[name], live.bindings[name]
	// Validate the observed descriptor even if its original request has gone.
	// An approved intent below already compares the full canonical bytes.
	if want.right == nil && strings.HasPrefix(name, prefix) {
		if role != nil {
			r, ok := parse(role.ObjectMeta)
			if !ok || !b.contains(r) {
				return none, conflict
			}
		}
		if binding != nil {
			r, ok := parse(binding.ObjectMeta)
			if !ok || !b.contains(r) {
				return none, conflict
			}
		}
	}
	for _, ref := range live.refs[name] {
		if ref != name || binding == nil {
			return none, conflict
		}
	}
	if want.verdict != auth.Allowed {
		return none, result(want.verdict, "need current authority or verified withdrawal for reserved pair")
	}
	if role != nil && !want.matchesRole(role) || binding != nil && !want.matchesBinding(binding) {
		return none, conflict
	}
	diff := difference{Change: Change{Actor: actor, Namespace: b.Namespace, Name: name, Right: want.right, Infrastructure: want.infrastructure}, expected: want.pair}
	switch {
	case want.retire && binding != nil:
		diff.Resource, diff.Verb = "rolebindings", "delete"
		diff.UID, diff.Version = string(binding.UID), binding.ResourceVersion
	case want.retire && role != nil:
		diff.Resource, diff.Verb = "roles", "delete"
		diff.UID, diff.Version = string(role.UID), role.ResourceVersion
	case !want.retire && role == nil:
		diff.Resource, diff.Verb = "roles", "create"
	case !want.retire && binding == nil:
		diff.Resource, diff.Verb = "rolebindings", "create"
	default:
		return none, base.Result{State: base.Converged}
	}
	return diff, base.Result{State: base.Pending}
}

func (d difference) deletion() metav1.DeleteOptions {
	uid, rv := types.UID(d.UID), d.Version
	propagation := metav1.DeletePropagationBackground
	return metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}, PropagationPolicy: &propagation}
}

func (b Boundary) apply(ctx context.Context, d difference) error {
	if d.Resource == "roles" {
		roles := b.API.Roles(b.Namespace)
		if d.Verb == "delete" {
			return roles.Delete(ctx, d.Name, d.deletion())
		}
		_, err := roles.Create(ctx, &d.expected.role, metav1.CreateOptions{FieldValidation: "Strict"})
		return err
	}
	bindings := b.API.RoleBindings(b.Namespace)
	if d.Verb == "delete" {
		return bindings.Delete(ctx, d.Name, d.deletion())
	}
	_, err := bindings.Create(ctx, &d.expected.binding, metav1.CreateOptions{FieldValidation: "Strict"})
	return err
}

func (b Boundary) recheck(ctx context.Context, env resources.Environment, actor Identity, name string) (difference, base.Result, error) {
	state, err := b.read(ctx)
	if err != nil {
		return difference{}, base.Result{}, err
	}
	s, err := b.Observe(ctx, env)
	if err != nil {
		return difference{}, base.Result{}, errObserve
	}
	desired := b.derive(s)
	diff, status := b.compare(actor, name, state, desired.desired[name])
	if status.State != base.Pending {
		return difference{}, status, nil
	}
	allowed, err := b.permit(ctx, s, diff.Change)
	if err != nil {
		return difference{}, base.Result{}, errObserve
	}
	if allowed != auth.Allowed {
		return difference{}, result(allowed, "need current invocation authority and verified enforcement"), nil
	}
	return diff, status, nil
}

// Reconciler is the same comparison under either authenticated client.
// The caller supplies only the ordinary Resources environment, never a
// requester-selected command or privilege switch.
type Reconciler struct {
	Boundary
	Actor Identity
}

func (r Reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	if !r.valid() || (r.Actor != r.Writer.identity() && r.Actor != r.Setup) {
		return result(auth.Blocked, "need verified target and isolated identity"), nil
	}
	env, _ := base.EnvironmentFrom[resources.Environment](ctx)
	s, err := r.Observe(ctx, env)
	if err != nil {
		return base.Result{}, errObserve
	}
	if !s.Time.Valid() {
		return result(auth.Unknown, "need trusted time bounds"), nil
	}
	if s.Protected != auth.Allowed {
		return result(s.Protected, "need verified target and ownership boundary"), nil
	}
	observed, err := r.read(ctx)
	if err != nil {
		return base.Result{}, err
	}
	inventory := r.derive(s)
	results := inventory.reports
	names := map[string]bool{}
	for name := range inventory.desired {
		names[name] = true
	}
	for name, role := range observed.roles {
		if r.reserved(name) {
			names[name] = true
		} else if marked(role.ObjectMeta) {
			results = append(results, result(auth.Blocked, "foreign managed Role"))
		}
	}
	for name, binding := range observed.bindings {
		if r.reserved(name) {
			names[name] = true
		} else if marked(binding.ObjectMeta) {
			results = append(results, result(auth.Blocked, "foreign managed RoleBinding"))
		}
	}
	for name := range observed.refs {
		if r.reserved(name) {
			names[name] = true
		}
	}
	if s.Guarded != auth.Allowed {
		results = append(results, result(s.Guarded, "delegation requires verified admission"))
	}
	var failures []error
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if err = ctx.Err(); err != nil {
			return base.Result{}, err
		}
		diff, res := r.compare(r.Actor, name, observed, inventory.desired[name])
		if res.State == base.Pending {
			res, err = r.change(ctx, env, diff)
			if err != nil {
				failures = append(failures, err)
				continue
			}
		}
		results = append(results, res)
	}
	if err = ctx.Err(); err != nil {
		return base.Result{}, err
	}
	return compose.Merge(results...), errors.Join(failures...)
}

func marked(m metav1.ObjectMeta) bool {
	_, label := m.Labels[managed]
	_, annotation := m.Annotations[descriptor]
	return label || annotation
}

func (r Reconciler) change(ctx context.Context, env resources.Environment, planned difference) (base.Result, error) {
	d, status, err := r.recheck(ctx, env, r.Actor, planned.Name)
	if err != nil || status.State != base.Pending {
		return status, err
	}
	if !reflect.DeepEqual(d, planned) {
		return result(auth.Unknown, "RBAC preconditions changed"), nil
	}
	if err = ctx.Err(); err != nil {
		return base.Result{}, err
	}
	writeErr := r.apply(ctx, d)
	// A transport error may follow a committed write. Never replay it here.
	after, err := r.read(ctx)
	if err != nil {
		return base.Result{}, err
	}
	var absent, exact bool
	if d.Resource == "roles" {
		obj := after.roles[d.Name]
		absent = obj == nil
		exact = !absent && d.expected.matchesRole(obj)
	} else {
		obj := after.bindings[d.Name]
		absent = obj == nil
		exact = !absent && d.expected.matchesBinding(obj)
	}
	if d.Verb == "create" && exact || d.Verb == "delete" && absent {
		return base.Result{State: base.Pending}, nil
	}
	if !absent && !exact || apierrors.IsForbidden(writeErr) || apierrors.IsInvalid(writeErr) {
		return result(auth.Blocked, "reserved object conflicts or admission refused the change"), nil
	}
	if writeErr != nil {
		return base.Result{}, errors.New("RBAC mutation unconfirmed")
	}
	return result(auth.Unknown, "verify pending RBAC change"), nil
}
