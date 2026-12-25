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
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apiserver/pkg/authentication/serviceaccount"

	"github.com/theking90000/chomage/base"
	auth "github.com/theking90000/chomage/packages/authorization"
	"github.com/theking90000/chomage/packages/compose"
)

type Identity struct{ Username, UID string }

// Reconciler needs only the Resources environment on the pass context.
type Reconciler struct{}

func (Reconciler) Reconcile(ctx context.Context) (base.Result, error) {
	if err := ctx.Err(); err != nil {
		return base.Result{}, err
	}
	env, err := connect(ctx, "")
	if err != nil {
		return base.Result{}, err
	}
	p, err := env.plan(ctx, nil)
	if err != nil {
		return base.Result{}, err
	}
	var failures []error
	for _, name := range slices.Sorted(maps.Keys(p.changes)) {
		if err := ctx.Err(); err != nil {
			return base.Result{}, err
		}
		status, err := env.change(ctx, p.changes[name])
		if err != nil {
			failures = append(failures, err)
			continue
		}
		p.results = append(p.results, status)
	}
	return compose.Merge(p.results...), errors.Join(append(failures, ctx.Err())...)
}

type intent struct {
	pair
	retire bool
}

type plan struct {
	writer, setup Identity
	reservations  []string
	changes       map[string]difference
	results       []base.Result
}

func (p plan) reserved(name string) bool {
	return name == writerRole || strings.HasPrefix(name, prefix) || slices.Contains(p.reservations, name)
}

// A nil caller means the reconciler itself. Admission uses the authenticated
// caller from the review and reads everything again as the guard.
func (e environment) plan(ctx context.Context, caller *Identity) (plan, error) {
	self, err := e.identity(ctx)
	if err != nil {
		return plan{}, err
	}
	ns, err := e.api.Resource(schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}).Get(ctx, e.namespace, metav1.GetOptions{})
	if err != nil || ns.GetName() != e.namespace || ns.GetUID() == "" {
		return plan{}, errRead
	}

	// TODO: not designed. Discover the protected writer, guard, setup
	// identity and reserved names for this cluster and namespace UID.
	if !writer.valid() || !guard.valid() || writer.Namespace == e.namespace || guard.Namespace == e.namespace ||
		!auth.Identifier(setup.Username) || !auth.Identifier(setup.UID) ||
		writer.identity().Username == guard.identity().Username || writer.UID == guard.UID ||
		setup.Username == writer.identity().Username || setup.Username == guard.identity().Username ||
		setup.UID == writer.UID || setup.UID == guard.UID {
		return plan{}, errRead
	}
	p := plan{writer: writer.identity(), setup: setup, reservations: reservations, changes: map[string]difference{}}
	actor := self
	if caller != nil {
		if self != guard.identity() {
			return plan{}, errRead
		}
		actor = *caller
	}
	if actor != p.writer && actor != p.setup {
		p.results = append(p.results, base.Result{State: base.Blocked, Message: "unrecognized RBAC writer"})
		return p, nil
	}

	// TODO: not designed. Obtain independent proof of ownership, isolation
	// and admission coverage, the trusted scope and the current time bounds.
	if !protected || !auth.Identifier(cluster) || !auth.Identifier(scope) || !window.Valid() {
		return plan{}, errRead
	}
	if !guarded {
		p.results = append(p.results, base.Result{State: base.Unknown, Message: "need verified admission"})
	}

	desired := map[string]intent{}
	// TODO: not designed. Read protected infrastructure declarations
	// and their continuing authority, including safe retirement.
	for _, i := range infrastructure {
		pair, ok := i.compile(e.namespace, string(ns.GetUID()), writer, guard)
		_, duplicate := desired[i.Name]
		if !ok || !p.reserved(i.Name) || duplicate || i.Authority != auth.Allowed {
			return plan{}, errRead
		}
		desired[i.Name] = intent{pair, i.Retire}
	}

	// TODO: not designed. Resolve requests to exact rights using protected
	// workload and API assignments. A request alone supplies no authority.
	for _, right := range requested {
		// TODO: not designed. Identify the trusted publisher, assignment and
		// scope requirements. Read the current grant and relationship collections.
		// Mandatory evidence must cover the whole native permission, including
		// all served versions and the combined rights of this identity.
		if evidence.Scope != scope || evidence.Time != window {
			p.results = append(p.results, base.Result{State: base.Unknown, Message: "need current authorization evidence"})
			continue
		}
		switch right.eligible(evidence, publisher, bound, assigned, p.writer, guard.identity(), p.setup) {
		case auth.Allowed:
			if err := addRight(desired, right, cluster, e.namespace, string(ns.GetUID()), false); err != nil {
				return plan{}, err
			}
		case auth.Blocked:
			p.results = append(p.results, base.Result{State: base.Blocked, Message: "request outside grant"})
		default:
			p.results = append(p.results, base.Result{State: base.Unknown, Message: "need grant evidence"})
		}
	}
	// TODO: not designed. Obtain positive withdrawal evidence for this
	// generation across every justification, even after the request is gone.
	for _, right := range withdrawn {
		if err := addRight(desired, right, cluster, e.namespace, string(ns.GetUID()), true); err != nil {
			return plan{}, err
		}
	}

	live, err := e.read(ctx)
	if err != nil {
		return plan{}, err
	}
	for name, obj := range live {
		if _, ok := desired[name]; ok {
			continue
		}
		if p.reserved(name) {
			p.results = append(p.results, base.Result{State: base.Unknown, Message: "need proof of ownership and withdrawal"})
		} else if obj.marked() {
			p.results = append(p.results, base.Result{State: base.Blocked, Message: "foreign managed RBAC object"})
		}
	}
	for name, want := range desired {
		d, status := live[name].compare(want)
		if status.State != base.Pending {
			p.results = append(p.results, status)
			continue
		}
		if ns.GetDeletionTimestamp() != nil && d.Verb == "create" || !p.mayManage(actor, d.Name, d.Verb) || !d.protected(guarded, isolated) {
			p.results = append(p.results, base.Result{State: base.Blocked, Message: "RBAC change requires verified authority and protection"})
			continue
		}
		p.changes[name] = d
	}
	return p, nil
}

func (p plan) mayManage(actor Identity, name, verb string) bool {
	if strings.HasPrefix(name, prefix) {
		return actor == p.writer || actor == p.setup && verb == "delete"
	}
	return actor == p.setup && p.reserved(name)
}

func (d difference) protected(guarded, isolated bool) bool {
	if guarded {
		return true
	}
	// Isolated setup can establish read access or revoke the writer.
	return isolated && !strings.HasPrefix(d.Name, prefix) && (d.Name != writerRole || d.Verb == "delete")
}

func addRight(desired map[string]intent, r Right, cluster, ns, uid string, retire bool) error {
	p, ok := r.compile()
	t := r.Capability.Target
	if !ok || t.Cluster != cluster || t.Namespace != ns || r.NamespaceUID != uid {
		return errRead
	}
	if prev, found := desired[p.role.Name]; found {
		if !prev.matchesRole(&p.role) || !prev.matchesBinding(&p.binding) {
			return errRead
		}
		// One complete grant is sufficient to keep a shared pair.
		retire = retire && prev.retire
	}
	desired[p.role.Name] = intent{p, retire}
	return nil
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
func (e environment) read(ctx context.Context) (map[string]observed, error) {
	live := map[string]observed{}
	for _, resource := range []string{"roles", "rolebindings"} {
		list, err := e.objects(resource).List(ctx, metav1.ListOptions{})
		if err != nil || list.GetContinue() != "" {
			return nil, errRead
		}
		for i := range list.Items {
			item := &list.Items[i]
			name := item.GetName()
			if name == "" || item.GetNamespace() != e.namespace || item.GetUID() == "" || item.GetResourceVersion() == "" {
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
	api := e.objects(d.Resource)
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

func (e environment) change(ctx context.Context, planned difference) (base.Result, error) {
	fresh, err := e.plan(ctx, nil)
	if err != nil {
		return base.Result{}, err
	}
	d, ok := fresh.changes[planned.Name]
	if !ok || !reflect.DeepEqual(planned, d) {
		return base.Result{State: base.Unknown, Message: "RBAC preconditions changed"}, nil
	}
	if err = ctx.Err(); err != nil {
		return base.Result{}, err
	}
	return e.verify(ctx, d, e.apply(ctx, d))
}

// A lost response can follow a committed write. Observe before retrying.
func (e environment) verify(ctx context.Context, d difference, writeErr error) (base.Result, error) {
	after, err := e.read(ctx)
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
	writerRole   = "access-writer"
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

func (o Operation) exact() auth.Capability {
	t := o.Target
	target := map[string]string{"cluster": t.Cluster, "namespace": t.Namespace, "group": t.Group, "resource": t.Resource}
	if t.Subresource != "" {
		target["subresource"] = t.Subresource
	}
	if t.Name != "" {
		target["name"] = t.Name
	}
	return auth.Capability{Action: o.Action, Target: target}
}

// Only the verified data-API assignment can establish safety. These syntax
// checks additionally exclude reserved APIs and unrepresentable operations.
func (o Operation) rule() (v1.PolicyRule, bool) {
	t := o.Target
	var rule v1.PolicyRule
	verb, ok := strings.CutPrefix(o.Action, actionPrefix)
	if !ok || !o.exact().Valid() || strings.Contains(t.Cluster, "/") ||
		len(validation.IsDNS1123Label(t.Namespace)) != 0 || len(validation.IsDNS1123Subdomain(t.Group)) != 0 ||
		len(validation.IsDNS1035Label(t.Resource)) != 0 || (t.Name != "" && len(validation.IsDNS1123Subdomain(t.Name)) != 0) {
		return rule, false
	}
	switch t.Group {
	case v1.GroupName, "authorization.chomage.dev", "credentials.chomage.dev", "apiextensions.k8s.io",
		"admissionregistration.k8s.io", "authentication.k8s.io", "authorization.k8s.io", "certificates.k8s.io",
		"apiregistration.k8s.io", "apps", "batch", "extensions", "policy", "node.k8s.io", "storage.k8s.io":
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

func objects(m metav1.ObjectMeta, rules []v1.PolicyRule, ns, name string) pair {
	return pair{
		role: v1.Role{ObjectMeta: m, Rules: rules},
		binding: v1.RoleBinding{ObjectMeta: *m.DeepCopy(), RoleRef: v1.RoleRef{APIGroup: v1.GroupName, Kind: "Role", Name: m.Name},
			Subjects: []v1.Subject{{Kind: "ServiceAccount", Namespace: ns, Name: name}}},
	}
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
	return objects(meta, []v1.PolicyRule{rule}, r.AccountNamespace, r.AccountName), true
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

// Infrastructure is a protected reservation with exact continuing authority.
// It is supplied by setup independently of all ordinary requests. Retirement
// retains the original declaration and proof of safe withdrawal.
type Infrastructure struct {
	Name, Owner, NamespaceUID string
	Account                   Account
	Rules                     []v1.PolicyRule
	Authority                 auth.Verdict
	Retire                    bool
}

type Account struct{ Namespace, Name, UID string }

func (a Account) identity() Identity {
	return Identity{serviceaccount.MakeUsername(a.Namespace, a.Name), a.UID}
}
func (a Account) valid() bool {
	return len(validation.IsDNS1123Label(a.Namespace)) == 0 && len(validation.IsDNS1123Subdomain(a.Name)) == 0 && auth.Identifier(a.UID)
}

func WriterRules() []v1.PolicyRule {
	return []v1.PolicyRule{
		{APIGroups: []string{v1.GroupName}, Resources: []string{"roles", "rolebindings"}, Verbs: []string{"get", "list", "create", "delete"}},
		{APIGroups: []string{v1.GroupName}, Resources: []string{"roles"}, Verbs: []string{"escalate", "bind"}},
	}
}

func (i Infrastructure) compile(namespace, namespaceUID string, writer, guard Account) (pair, bool) {
	if !auth.Identifier(i.Owner) || !i.Account.valid() || i.NamespaceUID != namespaceUID || len(i.Rules) == 0 ||
		strings.HasPrefix(i.Name, prefix) || len(validation.IsDNS1123Subdomain(i.Name)) != 0 {
		return pair{}, false
	}
	if i.Name == writerRole {
		if i.Account != writer || !reflect.DeepEqual(i.Rules, WriterRules()) {
			return pair{}, false
		}
	} else {
		actor := i.Account.identity()
		if (actor.Username == writer.identity().Username && i.Account != writer) ||
			(actor.Username == guard.identity().Username && i.Account != guard) {
			return pair{}, false
		}
		for _, rule := range i.Rules {
			if len(rule.NonResourceURLs) != 0 || len(rule.Verbs) == 0 || len(rule.Resources) == 0 || len(rule.APIGroups) == 0 {
				return pair{}, false
			}
			if slices.Contains(rule.APIGroups, "") && (slices.Contains(rule.Resources, "secrets") ||
				slices.Contains(rule.Resources, "serviceaccounts/token")) {
				return pair{}, false
			}
			for _, verb := range rule.Verbs {
				switch verb {
				case "get", "list", "watch":
				case "create", "update", "patch", "delete":
					if i.Account == writer || i.Account == guard {
						return pair{}, false
					}
					if slices.Contains(rule.APIGroups, v1.GroupName) {
						return pair{}, false
					}
				default:
					return pair{}, false
				}
			}
			for _, values := range [][]string{rule.APIGroups, rule.Resources, rule.ResourceNames} {
				for _, value := range values {
					if strings.Contains(value, "*") {
						return pair{}, false
					}
				}
			}
		}
	}
	return objects(metav1.ObjectMeta{Name: i.Name, Namespace: namespace}, i.Rules, i.Account.Namespace, i.Account.Name), true
}

// Kubernetes bindings have no expiry. Require a complete, enduring grant
// tied to the exact API assignment and the verified release.
func (r Right) eligible(e auth.Evidence, publisher string, bound, assigned auth.Requirement, controls ...Identity) auth.Verdict {
	if !auth.Identifier(publisher) {
		return auth.Blocked
	}
	account := Account{r.AccountNamespace, r.AccountName, r.AccountUID}.identity()
	for _, control := range controls {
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
	requested := e.Fact(publisher, auth.Relationship{Subject: p, Relation: actionPrefix + "requests", Object: op})
	if assigned.Subject != "recipient" || assigned.Object.Term != "capability" || assigned.Object.Ref != "" ||
		bound.Subject != "capability" || bound.Object.Term != "" || !auth.Identifier(bound.Object.Ref) {
		return auth.Blocked
	}
	// The authenticated assignment must cover this API incarnation. The
	// verifier checks the complete ceiling and the associated release.
	if !slices.ContainsFunc(e.Facts, func(o auth.Observation) bool {
		return o.By == assigned.By && o.Relation == assigned.Relation && o.Subject.Ref == r.Principal &&
			o.Object.Capability != nil && o.Object.Capability.Equal(c) && o.Inputs[r.APIAssignment] != ""
	}) {
		return auth.Unknown
	}
	// Check evaluates both required relationships on the witnessed path.
	e.Mandatory = auth.All(e.Mandatory, requested)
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
		if root.Until == "" && slices.Contains(root.Require, bound) && slices.Contains(root.Require, assigned) {
			return auth.Allowed
		}
		e.Withdrawn[id] = true
	}
}
