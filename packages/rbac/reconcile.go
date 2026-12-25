// Package rbac maintains one immutable Role and RoleBinding per authorized
// namespaced right. The admission guard independently checks each change.
package rbac

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"

	v1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/authorization"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/kubernetes-capabilities"
)

// Reconciler projects already authorized rights into namespaced RBAC.
type Reconciler struct{}

func (Reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	env, err := connect(ctx)
	if err != nil {
		return base.Result{}, err
	}
	desired, err := env.desired(ctx)
	if err != nil {
		return base.Result{}, err
	}
	// A namespace may still have managed objects after its last permission
	// disappears. Observe it independently of the desired set.
	live, err := env.read(ctx, metav1.NamespaceAll)
	if err != nil {
		return base.Result{}, err
	}
	var results []base.Result
	var failures []error
	for key := range desired.keys(live) {
		if err := ctx.Err(); err != nil {
			return base.Result{}, err
		}
		d, status := desired.compare(key, live[key])
		if status.State == base.Pending {
			status, err = env.change(ctx, d)
			if err != nil {
				failures = append(failures, err)
				continue
			}
		}
		results = append(results, status)
	}
	return compose.Merge(results...), errors.Join(append(failures, ctx.Err())...)
}

type inventory map[types.NamespacedName]pair

// The writer and guard independently require a complete, current read.
func (e environment) desired(ctx context.Context) (inventory, error) {
	// TODO: not designed. Discover the authoritative inventory of authorized
	// permissions through Resources. Only a verified complete read may return
	// an empty set. Missing, stale or partial evidence must return an error.
	return project(authorized)
}

// The RBAC descriptor records enough to verify either half of an immutable
// pair after a restart, even if the permission no longer exists.
type projection struct {
	Capability authorization.Capability `json:"capability"`
	Scope      capabilities.Scope       `json:"scope"`
	Account    types.NamespacedName     `json:"account"`
	Assignment []byte                   `json:"assignment"`
}

func project(authorized []projection) (inventory, error) {
	if authorized == nil {
		return nil, errors.New("missing authorized permission inventory")
	}
	desired := inventory{}
	for _, input := range authorized {
		p, err := input.pair()
		if err != nil {
			return nil, err
		}
		key := p.key()
		if previous, found := desired[key]; found && (!previous.matchesRole(&p.role) || !previous.matchesBinding(&p.binding)) {
			return nil, errors.New("conflicting RBAC descriptors")
		}
		desired[key] = p
	}
	return desired, nil
}

func (desired inventory) keys(live map[types.NamespacedName]observed) map[types.NamespacedName]bool {
	keys := map[types.NamespacedName]bool{}
	for key := range desired {
		keys[key] = true
	}
	for key, obj := range live {
		if strings.HasPrefix(key.Name, prefix) || obj.marked() {
			keys[key] = true
		}
	}
	return keys
}

var errRead = errors.New("cannot establish current RBAC inventory")

type observed struct {
	role       *v1.Role
	binding    *v1.RoleBinding
	foreignRef bool
}

func marked(m metav1.ObjectMeta) bool {
	_, label := m.Labels[managed]
	_, annotation := m.Annotations[descriptor]
	return label || annotation
}

func (o observed) marked() bool {
	return o.role != nil && marked(o.role.ObjectMeta) || o.binding != nil && marked(o.binding.ObjectMeta)
}

// Read both complete collections, including bindings outside the reserved
// names. A foreign reference would activate as soon as the Role appeared.
func (e environment) read(ctx context.Context, namespace string) (map[types.NamespacedName]observed, error) {
	live := map[types.NamespacedName]observed{}
	for _, resource := range []string{"roles", "rolebindings"} {
		list, err := e.objects(namespace, resource).List(ctx, metav1.ListOptions{})
		if err != nil || list.GetContinue() != "" {
			return nil, errRead
		}
		for i := range list.Items {
			item := &list.Items[i]
			key := types.NamespacedName{Namespace: item.GetNamespace(), Name: item.GetName()}
			if key.Name == "" || key.Namespace == "" || item.GetUID() == "" || item.GetResourceVersion() == "" ||
				(namespace != metav1.NamespaceAll && key.Namespace != namespace) {
				return nil, errRead
			}
			obj := live[key]
			raw, err := item.MarshalJSON()
			if err != nil {
				return nil, errRead
			}
			if resource == "roles" {
				if obj.role != nil || !decodeStrict(raw, &obj.role) {
					return nil, errRead
				}
			} else {
				if obj.binding != nil || !decodeStrict(raw, &obj.binding) {
					return nil, errRead
				}
				if ref := obj.binding.RoleRef; ref.Kind == "Role" && ref.Name != key.Name {
					roleKey := types.NamespacedName{Namespace: key.Namespace, Name: ref.Name}
					target := live[roleKey]
					target.foreignRef = true
					live[roleKey] = target
				}
			}
			live[key] = obj
		}
	}
	return live, nil
}

type difference struct {
	Name, Resource, Verb string
	UID, Version         string
	expected             pair
}

func (desired inventory) compare(key types.NamespacedName, o observed) (difference, base.Result) {
	if desired == nil {
		return difference{}, base.Result{State: base.Unknown, Message: "missing authorized permission inventory"}
	}
	conflict := base.Result{State: base.Blocked, Message: "RBAC identity, ownership or reference conflict"}
	if o.foreignRef {
		return difference{}, conflict
	}
	want, present := desired[key]
	if !present {
		// Reconstruct only to verify ownership. A stored descriptor can
		// never authorize creation. Either object can survive interruption.
		var input projection
		var data string
		switch {
		case o.binding != nil:
			data = o.binding.Annotations[descriptor]
		case o.role != nil:
			data = o.role.Annotations[descriptor]
		default:
			return difference{}, base.Result{State: base.Converged}
		}
		if !decodeStrict([]byte(data), &input) {
			return difference{}, conflict
		}
		var err error
		want, err = input.pair()
		if err != nil || want.key() != key {
			return difference{}, conflict
		}
	}
	if o.role != nil && !want.matchesRole(o.role) || o.binding != nil && !want.matchesBinding(o.binding) {
		return difference{}, conflict
	}
	d := difference{Name: key.Name, expected: want}
	switch {
	case !present && o.binding != nil:
		d.Resource, d.Verb, d.UID, d.Version = "rolebindings", "delete", string(o.binding.UID), o.binding.ResourceVersion
	case !present && o.role != nil:
		d.Resource, d.Verb, d.UID, d.Version = "roles", "delete", string(o.role.UID), o.role.ResourceVersion
	case present && o.role == nil:
		d.Resource, d.Verb = "roles", "create"
	case present && o.binding == nil:
		d.Resource, d.Verb = "rolebindings", "create"
	default:
		return difference{}, base.Result{State: base.Converged}
	}
	return d, base.Result{State: base.Pending}
}

func (d difference) deletion() metav1.DeleteOptions {
	uid, rv := types.UID(d.UID), d.Version
	propagation := metav1.DeletePropagationBackground
	return metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}, PropagationPolicy: &propagation}
}

func (e environment) apply(ctx context.Context, d difference) error {
	api := e.objects(d.expected.role.Namespace, d.Resource)
	if d.Verb == "delete" {
		return api.Delete(ctx, d.Name, d.deletion())
	}
	var obj any = &d.expected.role
	kind := "Role"
	if d.Resource == "rolebindings" {
		obj = &d.expected.binding
		kind = "RoleBinding"
	}
	raw, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		return err
	}
	u := &unstructured.Unstructured{Object: raw}
	u.SetKind(kind)
	u.SetAPIVersion(v1.SchemeGroupVersion.String())
	_, err = api.Create(ctx, u, metav1.CreateOptions{FieldValidation: "Strict"})
	return err
}

// Recompute the exact next change immediately before writing or admitting it.
func (e environment) next(ctx context.Context, namespace, name string) (difference, base.Result, error) {
	desired, err := e.desired(ctx)
	if err != nil {
		return difference{}, base.Result{}, err
	}
	live, err := e.read(ctx, namespace)
	if err != nil {
		return difference{}, base.Result{}, err
	}
	key := types.NamespacedName{Namespace: namespace, Name: name}
	d, status := desired.compare(key, live[key])
	return d, status, nil
}

func (e environment) change(ctx context.Context, planned difference) (base.Result, error) {
	d, status, err := e.next(ctx, planned.expected.role.Namespace, planned.Name)
	if err != nil || status.State != base.Pending {
		return status, err
	}
	if !reflect.DeepEqual(planned, d) {
		return base.Result{State: base.Unknown, Message: "RBAC preconditions changed"}, nil
	}
	if err = ctx.Err(); err != nil {
		return base.Result{}, err
	}
	return e.verify(ctx, d, e.apply(ctx, d))
}

// A lost response can follow a committed write. Observe before retrying.
func (e environment) verify(ctx context.Context, d difference, writeErr error) (base.Result, error) {
	after, err := e.read(ctx, d.expected.role.Namespace)
	if err != nil {
		return base.Result{}, err
	}
	o := after[d.expected.key()]
	absent, exact := o.role == nil, o.role != nil && d.expected.matchesRole(o.role)
	if d.Resource == "rolebindings" {
		absent, exact = o.binding == nil, o.binding != nil && d.expected.matchesBinding(o.binding)
	}
	if d.Verb == "create" && exact || d.Verb == "delete" && absent {
		return base.Result{State: base.Pending}, nil
	}
	if !absent && !exact || apierrors.IsForbidden(writeErr) || apierrors.IsInvalid(writeErr) {
		return base.Result{State: base.Blocked, Message: "RBAC conflict or write refused"}, nil
	}
	if writeErr != nil {
		return base.Result{}, errors.New("RBAC mutation unconfirmed")
	}
	return base.Result{State: base.Unknown, Message: "verify pending RBAC change"}, nil
}

const (
	prefix     = "chomage-g-"
	managed    = "rbac.chomage.dev/managed"
	descriptor = "rbac.chomage.dev/descriptor"
)

// A native rule represents one exact operation. Kubernetes spells
// subresources as resource/subresource and names as resourceNames.
func policyRule(op capabilities.Operation) v1.PolicyRule {
	resource, group := op.Target.SplitResource()
	if op.Target.Subresource != "" {
		resource += "/" + op.Target.Subresource
	}
	rule := v1.PolicyRule{APIGroups: []string{group}, Resources: []string{resource}, Verbs: []string{op.Verb}}
	if op.Target.Name != "" {
		rule.ResourceNames = []string{op.Target.Name}
	}
	return rule
}

type pair struct {
	role    v1.Role
	binding v1.RoleBinding
}

func (p pair) key() types.NamespacedName {
	return types.NamespacedName{Namespace: p.role.Namespace, Name: p.role.Name}
}

func (p projection) pair() (pair, error) {
	op, ok := capabilities.Parse(p.Capability, p.Scope)
	if !ok {
		return pair{}, errors.New("invalid Kubernetes capability")
	}
	// A namespaced Role cannot express cluster-wide access.
	if op.Target.Namespace == "" {
		return pair{}, errors.New("RBAC projection requires a single target namespace")
	}
	if p.Account.Namespace == "" || p.Account.Name == "" || len(p.Assignment) == 0 {
		return pair{}, errors.New("missing RBAC assignment identity")
	}
	data, err := json.Marshal(p)
	if err != nil {
		return pair{}, err
	}
	sum := sha256.Sum256(data)
	name := prefix + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:]))
	meta := metav1.ObjectMeta{Name: name, Namespace: op.Target.Namespace,
		Labels: map[string]string{managed: "true"}, Annotations: map[string]string{descriptor: string(data)}}
	return pair{
		role: v1.Role{ObjectMeta: meta, Rules: []v1.PolicyRule{policyRule(op)}},
		binding: v1.RoleBinding{
			ObjectMeta: *meta.DeepCopy(),
			RoleRef:    v1.RoleRef{APIGroup: v1.GroupName, Kind: "Role", Name: name},
			Subjects:   []v1.Subject{{Kind: "ServiceAccount", Namespace: p.Account.Namespace, Name: p.Account.Name}},
		},
	}, nil
}

func sameMetadata(got, want metav1.ObjectMeta) bool {
	return got.Name == want.Name && got.Namespace == want.Namespace && got.GenerateName == "" && got.DeletionTimestamp == nil &&
		got.DeletionGracePeriodSeconds == nil && len(got.OwnerReferences) == 0 && len(got.Finalizers) == 0 &&
		maps.Equal(got.Labels, want.Labels) && maps.Equal(got.Annotations, want.Annotations)
}

func (p pair) matchesRole(r *v1.Role) bool {
	return sameMetadata(r.ObjectMeta, p.role.ObjectMeta) && reflect.DeepEqual(r.Rules, p.role.Rules)
}
func (p pair) matchesBinding(b *v1.RoleBinding) bool {
	return sameMetadata(b.ObjectMeta, p.binding.ObjectMeta) && b.RoleRef == p.binding.RoleRef && slices.Equal(b.Subjects, p.binding.Subjects)
}
