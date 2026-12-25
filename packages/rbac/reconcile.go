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
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/base"
	auth "github.com/theking90000/chomage/packages/authorization"
	"github.com/theking90000/chomage/packages/compose"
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
	var results []base.Result
	var failures []error
	for namespace, pairs := range desired {
		live, err := env.read(ctx, namespace)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		for name, obj := range live {
			if _, known := pairs[name]; !known && (strings.HasPrefix(name, prefix) || obj.marked()) {
				results = append(results, base.Result{State: base.Unknown, Message: "no verified intent for existing RBAC object"})
			}
		}
		for name, want := range pairs {
			if err := ctx.Err(); err != nil {
				return base.Result{}, err
			}
			d, status := live[name].compare(want)
			if status.State == base.Pending {
				status, err = env.change(ctx, d)
				if err != nil {
					failures = append(failures, err)
					continue
				}
			}
			results = append(results, status)
		}
	}
	return compose.Merge(results...), errors.Join(append(failures, ctx.Err())...)
}

type intent struct {
	pair
	retire bool
}

type inventory map[string]map[string]intent // namespace → pair name → desired state

// Both the writer and the independent guard read fresh intent here.
func (e environment) desired(ctx context.Context) (inventory, error) {
	// TODO: not designed. Read this cluster's authorized permissions and
	// proven withdrawals through Resources. Absence is never withdrawal.
	return project(authorized, withdrawn)
}

func project(authorized, withdrawn []Right) (inventory, error) {
	// An authorization still backed by any grant wins over a withdrawal.
	retire := make(map[Right]bool)
	for _, right := range withdrawn {
		retire[right] = true
	}
	for _, right := range authorized {
		retire[right] = false
	}

	desired := inventory{}
	for right, remove := range retire {
		p, ok := right.compile()
		if !ok {
			return nil, errors.New("permission has no exact RBAC projection")
		}
		ns, name := p.role.Namespace, p.role.Name
		if desired[ns] == nil {
			desired[ns] = map[string]intent{}
		}
		if _, duplicate := desired[ns][name]; duplicate {
			return nil, errors.New("conflicting RBAC descriptors")
		}
		desired[ns][name] = intent{p, remove}
	}
	return desired, nil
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
func (e environment) read(ctx context.Context, namespace string) (map[string]observed, error) {
	live := map[string]observed{}
	for _, resource := range []string{"roles", "rolebindings"} {
		list, err := e.objects(namespace, resource).List(ctx, metav1.ListOptions{})
		if err != nil || list.GetContinue() != "" {
			return nil, errRead
		}
		for i := range list.Items {
			item := &list.Items[i]
			name := item.GetName()
			if name == "" || item.GetNamespace() != namespace || item.GetUID() == "" || item.GetResourceVersion() == "" {
				return nil, errRead
			}
			obj := live[name]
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
				if ref := obj.binding.RoleRef; ref.Kind == "Role" && ref.Name != name {
					target := live[ref.Name]
					target.foreignRef = true
					live[ref.Name] = target
				}
			}
			live[name] = obj
		}
	}
	return live, nil
}

type difference struct {
	Name, Resource, Verb string
	UID, Version         string
	expected             pair
}

func (o observed) compare(want intent) (difference, base.Result) {
	if o.foreignRef || o.role != nil && !want.matchesRole(o.role) || o.binding != nil && !want.matchesBinding(o.binding) {
		return difference{}, base.Result{State: base.Blocked, Message: "RBAC identity, ownership or reference conflict"}
	}
	d := difference{Name: want.role.Name, expected: want.pair}
	switch {
	case want.retire && o.binding != nil:
		d.Resource, d.Verb, d.UID, d.Version = "rolebindings", "delete", string(o.binding.UID), o.binding.ResourceVersion
	case want.retire && o.role != nil:
		d.Resource, d.Verb, d.UID, d.Version = "roles", "delete", string(o.role.UID), o.role.ResourceVersion
	case !want.retire && o.role == nil:
		d.Resource, d.Verb = "roles", "create"
	case !want.retire && o.binding == nil:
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
	want, found := desired[namespace][name]
	if !found {
		return difference{}, base.Result{State: base.Unknown, Message: "RBAC intent unavailable"}, nil
	}
	live, err := e.read(ctx, namespace)
	if err != nil {
		return difference{}, base.Result{}, err
	}
	d, status := live[name].compare(want)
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
	o := after[d.Name]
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
	prefix       = "chomage-g-"
	managed      = "rbac.chomage.dev/managed"
	descriptor   = "rbac.chomage.dev/descriptor"
	actionPrefix = "resources.chomage.dev/v1/"
)

// Right identifies one assignment generation. All fields are immutable
// references except the exact operation, which is itself part of the identity.
type Right struct {
	Capability       Operation `json:"capability"`
	NamespaceUID     string    `json:"namespaceUID"`
	APIAssignment    string    `json:"apiAssignment"`
	Principal        string    `json:"principal"`
	Release          string    `json:"release"`
	AccountNamespace string    `json:"accountNamespace"`
	AccountName      string    `json:"accountName"`
	AccountUID       string    `json:"accountUID"`
}

type Operation struct {
	Action string `json:"action"`
	Target Target `json:"target"`
}

type Target struct {
	Cluster     string `json:"cluster"`
	Namespace   string `json:"namespace"`
	Group       string `json:"group"`
	Resource    string `json:"resource"`
	Subresource string `json:"subresource,omitempty"`
	Name        string `json:"name,omitempty"`
}

// Reject operations that would require widening the requested permission.
func (o Operation) rule() (v1.PolicyRule, bool) {
	t := o.Target
	var rule v1.PolicyRule
	verb, ok := strings.CutPrefix(o.Action, actionPrefix)
	if !ok || !auth.Identifier(o.Action) || !auth.Identifier(t.Cluster) || strings.Contains(t.Cluster, "/") ||
		len(validation.IsDNS1123Label(t.Namespace)) != 0 || len(validation.IsDNS1123Subdomain(t.Group)) != 0 ||
		len(validation.IsDNS1035Label(t.Resource)) != 0 || (t.Name != "" && len(validation.IsDNS1123Subdomain(t.Name)) != 0) {
		return rule, false
	}
	if t.Group == v1.GroupName {
		return rule, false
	}
	switch verb {
	case "get", "patch", "update":
		if t.Subresource != "" && t.Subresource != "status" {
			return rule, false
		}
	case "list", "watch", "create":
		if t.Name != "" || t.Subresource != "" {
			return rule, false
		}
	case "delete":
		if t.Subresource != "" {
			return rule, false
		}
	default:
		return rule, false
	}
	resource := t.Resource
	if t.Subresource != "" {
		resource += "/" + t.Subresource
	}
	rule = v1.PolicyRule{APIGroups: []string{t.Group}, Resources: []string{resource}, Verbs: []string{verb}}
	if t.Name != "" {
		rule.ResourceNames = []string{t.Name}
	}
	return rule, true
}

type encoding struct {
	Format string `json:"format"`
	Right
}

type pair struct {
	role    v1.Role
	binding v1.RoleBinding
}

func (r Right) compile() (pair, bool) {
	rule, ok := r.Capability.rule()
	if !ok || len(validation.IsDNS1123Label(r.AccountNamespace)) != 0 || len(validation.IsDNS1123Subdomain(r.AccountName)) != 0 {
		return pair{}, false
	}
	for _, ref := range []string{r.NamespaceUID, r.APIAssignment, r.Principal, r.Release, r.AccountUID} {
		if !auth.Identifier(ref) {
			return pair{}, false
		}
	}
	data, err := json.Marshal(encoding{"v1", r})
	if err != nil {
		return pair{}, false
	}
	sum := sha256.Sum256(data)
	name := prefix + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:]))
	meta := metav1.ObjectMeta{Name: name, Namespace: r.Capability.Target.Namespace,
		Labels: map[string]string{managed: "true"}, Annotations: map[string]string{descriptor: string(data)}}
	return pair{
		role: v1.Role{ObjectMeta: meta, Rules: []v1.PolicyRule{rule}},
		binding: v1.RoleBinding{
			ObjectMeta: *meta.DeepCopy(),
			RoleRef:    v1.RoleRef{APIGroup: v1.GroupName, Kind: "Role", Name: name},
			Subjects:   []v1.Subject{{Kind: "ServiceAccount", Namespace: r.AccountNamespace, Name: r.AccountName}},
		},
	}, true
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
