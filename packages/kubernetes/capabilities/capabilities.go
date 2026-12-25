// Package capabilities defines Kubernetes operations in Authorization's
// capability format. The caller's environment selects the cluster.
package capabilities

import (
	"regexp"
	"strings"

	"github.com/theking90000/chomage/packages/authorization"
)

// ActionPrefix versions the contract across all served resource versions.
const ActionPrefix = "kubernetes.chomage.dev/v1/"

const (
	Get              = "get"
	List             = "list"
	Watch            = "watch"
	Create           = "create"
	Update           = "update"
	Patch            = "patch"
	Delete           = "delete"
	DeleteCollection = "deletecollection"
)

// Scope is a property of the resource kind, supplied for validation only.
// A missing namespace alone cannot distinguish the two scopes.
type Scope uint8

const (
	Namespaced Scope = iota + 1
	ClusterScoped
)

type Operation struct {
	Verb   string
	Target Target
}

// Target identifies a resource by plural or plural.apiGroup. Empty Name
// and Namespace leave those dimensions unrestricted. Empty Subresource
// selects the main resource.
type Target struct {
	Resource    string
	Namespace   string
	Name        string
	Subresource string
}

// SplitResource preserves dots within the group. The core group is empty.
func (t Target) SplitResource() (plural, group string) {
	plural, group, _ = strings.Cut(t.Resource, ".")
	return plural, group
}

var (
	label   = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	literal = regexp.MustCompile(`^[A-Za-z0-9_:.@-]+$`)
)

func (op Operation) valid(scope Scope) bool {
	t := op.Target
	switch op.Verb {
	case Get, Update, Patch, Delete:
		if t.Name != "" && (!literal.MatchString(t.Name) || t.Name == "." || t.Name == "..") {
			return false
		}
	case List, Watch, Create, DeleteCollection:
		if t.Name != "" {
			return false
		}
	default:
		return false
	}
	switch scope {
	case Namespaced:
		if t.Namespace != "" && (len(t.Namespace) > 63 || !label.MatchString(t.Namespace)) {
			return false
		}
	case ClusterScoped:
		if t.Namespace != "" {
			return false
		}
	default:
		return false
	}
	for part := range strings.SplitSeq(t.Resource, ".") {
		if !label.MatchString(part) {
			return false
		}
	}
	return t.Subresource == "" || label.MatchString(t.Subresource)
}

// Capability builds a fresh target map, omitting absent restrictions.
func (op Operation) Capability(scope Scope) (authorization.Capability, bool) {
	t := op.Target
	fields := map[string]string{"resource": t.Resource}
	if t.Namespace != "" {
		fields["namespace"] = t.Namespace
	}
	if t.Name != "" {
		fields["name"] = t.Name
	}
	if t.Subresource != "" {
		fields["subresource"] = t.Subresource
	}
	c := authorization.Capability{Action: ActionPrefix + op.Verb, Target: fields}
	if !c.Valid() || !op.valid(scope) {
		return authorization.Capability{}, false
	}
	return c, true
}

// Parse accepts only the exact contract spelling. Extra fields and explicit
// empty values must never disappear during conversion.
func Parse(c authorization.Capability, scope Scope) (Operation, bool) {
	verb, ok := strings.CutPrefix(c.Action, ActionPrefix)
	if !ok {
		return Operation{}, false
	}
	op := Operation{Verb: verb, Target: Target{
		Resource: c.Target["resource"], Namespace: c.Target["namespace"],
		Name: c.Target["name"], Subresource: c.Target["subresource"],
	}}
	canonical, ok := op.Capability(scope)
	if !ok || !canonical.Equal(c) {
		return Operation{}, false
	}
	return op, true
}
