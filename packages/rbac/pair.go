// Package rbac reconciles exact namespaced Kubernetes rights. The independently
// deployed admission guard derives the same changes under its own read authority.
package rbac

import (
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	v1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apiserver/pkg/authentication/serviceaccount"

	auth "github.com/theking90000/chomage/packages/authorization"
)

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

func parse(m metav1.ObjectMeta) (Right, bool) {
	var d encoding
	raw := m.Annotations[descriptor]
	if len(raw) > 32<<10 || !utf8.ValidString(raw) || json.Unmarshal([]byte(raw), &d) != nil {
		return Right{}, false
	}
	pair, ok := d.compile()
	return d.Right, ok && sameMetadata(m, pair.role.ObjectMeta)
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

func (i Infrastructure) compile(b Boundary) (pair, bool) {
	if !auth.Identifier(i.Owner) || !i.Account.valid() || i.NamespaceUID != b.NamespaceUID || len(i.Rules) == 0 ||
		strings.HasPrefix(i.Name, prefix) || len(validation.IsDNS1123Subdomain(i.Name)) != 0 {
		return pair{}, false
	}
	if i.Name == writerRole {
		if i.Account != b.Writer || !reflect.DeepEqual(i.Rules, WriterRules()) {
			return pair{}, false
		}
	} else {
		actor := i.Account.identity()
		if (actor.Username == b.Writer.identity().Username && i.Account != b.Writer) ||
			(actor.Username == b.Guard.identity().Username && i.Account != b.Guard) {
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
					if i.Account == b.Writer || i.Account == b.Guard {
						return pair{}, false
					}
					for _, group := range rule.APIGroups {
						if group == v1.GroupName {
							return pair{}, false
						}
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
	return objects(metav1.ObjectMeta{Name: i.Name, Namespace: b.Namespace}, i.Rules, i.Account.Namespace, i.Account.Name), true
}
