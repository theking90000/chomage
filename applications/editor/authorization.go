package main

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/core/definitions"
	"github.com/theking90000/chomage/applications/editor/api"
	"github.com/theking90000/chomage/configuration/catalog"

	"github.com/theking90000/chomage/applications/updater/api"
	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/configuration/transactions"
	"github.com/theking90000/chomage/distribution"
	auth "k8s.io/api/authentication/v1"
	authz "k8s.io/api/authorization/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var errReview = errors.New("Kubernetes access review unavailable")

// Only TokenReview supplies the identity. Forward every authenticated attribute
// so Kubernetes evaluates the same subject for user, group and webhook rules.
func (s *server) authenticate(ctx context.Context, header string) (authz.SubjectAccessReviewSpec, error) {
	var subject authz.SubjectAccessReviewSpec
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || token == "" {
		return subject, errAccess
	}
	review := auth.TokenReview{Spec: auth.TokenReviewSpec{Token: token, Audiences: []string{namespace}}}
	if s.kube.Create(ctx, &review) != nil {
		return subject, errReview
	}
	status := review.Status
	user := status.User
	if !status.Authenticated || status.Error != "" || !slices.Contains(status.Audiences, namespace) ||
		!strings.HasPrefix(user.Username, "system:serviceaccount:") || user.UID == "" {
		return subject, errAccess
	}
	subject.User, subject.UID, subject.Groups = user.Username, user.UID, user.Groups
	subject.Extra = make(map[string]authz.ExtraValue, len(user.Extra))
	for key, value := range user.Extra {
		subject.Extra[key] = authz.ExtraValue(value)
	}
	return subject, nil
}

type permission struct {
	id                resources.ResourceID
	verb, subresource string
}

func readPermission(id resources.ResourceID) permission {
	verb := "list"
	if id.Name != "" {
		verb = "get"
	}
	return permission{id, verb, ""}
}

// Before fetching Git, require at least one list grant for aggregate reads
// and check every requested operation otherwise. An external kind's plural
// is known only after live discovery, so this check cannot authorize
// a response, a preview or a commit.
func (s *server) preflight(ctx context.Context, subject authz.SubjectAccessReviewSpec, id resources.ResourceID, checks []permission) error {
	if len(checks) == 0 {
		if id.Kind == "" {
			for _, k := range distribution.Catalog().Kinds() {
				if err := s.review(ctx, subject, readPermission(id), editorapi.GitResource(k.Group, k.Resource)); err != errAccess {
					return err
				}
			}
		}
		checks = []permission{readPermission(id)}
	}
	for _, p := range checks {
		resource := editorapi.GitCatalog
		if plural := distribution.ResourceName(p.id.Group, p.id.Kind); plural != "" {
			resource = editorapi.GitResource(p.id.Group, plural)
		} else if p.id.Kind != "" && !catalog.ExternalGroup(p.id.Group) {
			return errAccess
		}
		if err := s.review(ctx, subject, p, resource); err != nil {
			return err
		}
	}
	return nil
}

func (s *server) review(ctx context.Context, subject authz.SubjectAccessReviewSpec, p permission, resource string) error {
	// The instance sync namespace holds the editor grants. Only TokenReview
	// supplies the subject and only the installed binding supplies the scope.
	if s.binding.Namespace == "" {
		return errAccess
	}
	subject.ResourceAttributes = &authz.ResourceAttributes{
		Namespace: s.binding.Namespace, Group: editorapi.GitGroup, Version: "v1", Verb: p.verb,
		Resource: resource, Name: p.id.Name, Subresource: p.subresource,
	}
	review := authz.SubjectAccessReview{Spec: subject}
	if s.kube.Create(ctx, &review) != nil || review.Status.EvaluationError != "" {
		return errReview
	}
	if !review.Status.Allowed || review.Status.Denied {
		return errAccess
	}
	return nil
}

type authorization struct {
	*server
	schemas *catalog.Catalog
}

// Ordinary operations only need the distribution. For aggregate reads,
// external kinds and grant edits, use the currently verified providers.
// An incomplete discovery can only reduce what this request may access.
func (s *server) access(ctx context.Context, id resources.ResourceID, checks []permission) authorization {
	discover := len(checks) == 0 && (id.Kind == "" || catalog.ExternalGroup(id.Group))
	for _, p := range checks {
		if catalog.ExternalGroup(p.id.Group) || p.id.Group == editorapi.Group && p.id.Kind == "Permission" {
			discover = true
			break
		}
	}
	if discover {
		selected, _ := definitions.Discover(ctx, distribution.Catalog(), s.getObject, s.listObjects)
		if selected != nil {
			return authorization{s, selected}
		}
	}
	return authorization{s, distribution.Catalog()}
}

func (s *server) listObjects(ctx context.Context, api, kind, namespace string) ([]map[string]any, error) {
	var list unstructured.UnstructuredList
	list.SetAPIVersion(api)
	list.SetKind(kind + "List")
	if err := s.kube.List(ctx, &list, client.InNamespace(namespace)); err != nil {
		return nil, err
	}
	if list.GetContinue() != "" || list.GetRemainingItemCount() != nil && *list.GetRemainingItemCount() != 0 {
		return nil, errors.New("incomplete Application list")
	}
	out := make([]map[string]any, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, list.Items[i].Object)
	}
	return out, nil
}

func (s *server) getObject(ctx context.Context, api, kind, namespace, name string) (map[string]any, error) {
	var object unstructured.Unstructured
	object.SetAPIVersion(api)
	object.SetKind(kind)
	err := s.kube.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &object)
	if err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	return object.Object, nil
}

func (s authorization) check(ctx context.Context, subject authz.SubjectAccessReviewSpec, p permission) error {
	k := s.schemas.Lookup(p.id.GroupKind())
	if k.Resource == "" {
		return errAccess
	}
	return s.review(ctx, subject, p, editorapi.GitResource(k.Group, k.Resource))
}

// An aggregate list checks each kind, even when it has no declarations.
// A named read never inherits list authorization or discloses a denied name.
type visibility struct {
	kinds      map[catalog.GroupKind]string
	ciphertext bool
}

func (s authorization) reads(ctx context.Context, subject authz.SubjectAccessReviewSpec, id resources.ResourceID) (visibility, error) {
	view := visibility{kinds: map[catalog.GroupKind]string{}}
	if id.Kind != "" {
		if err := s.check(ctx, subject, readPermission(id)); err != nil {
			return view, err
		}
		view.kinds[id.GroupKind()] = s.schemas.Lookup(id.GroupKind()).APIVersion()
		if id.Group == coreapi.Group && id.Kind == "Key" && id.Name != "" {
			err := s.check(ctx, subject, permission{id, "get", "ciphertext"})
			if err == errReview {
				return view, err
			}
			view.ciphertext = err == nil
		}
	} else {
		for _, kind := range s.schemas.Kinds() {
			id := resources.ResourceID{Group: kind.Group, Kind: kind.Kind}
			err := s.check(ctx, subject, permission{id, "list", ""})
			if err == errReview {
				return view, err
			}
			if err == nil {
				view.kinds[id.GroupKind()] = kind.APIVersion()
			}
		}
	}
	if len(view.kinds) == 0 {
		return view, errAccess
	}
	return view, nil
}

func requested(ops []transactions.Operation) ([]permission, error) {
	if len(ops) == 0 || len(ops) > resources.MaxFiles {
		return nil, errAccess
	}
	var checks []permission
	for _, op := range ops {
		id := op.Identity()
		if !coreapi.Name(id.Name) || id.Group == "" || id.Kind == "" {
			return nil, errAccess
		}
		switch op.Op {
		case "patch", "delete":
			// The client sees the existing spec in the preview.
			checks = append(checks, permission{id, "get", ""})
		case "create":
		default:
			return nil, errAccess
		}
		checks = append(checks, permission{id, op.Op, ""})
	}
	return checks, nil
}

func (s authorization) require(ctx context.Context, subject authz.SubjectAccessReviewSpec, checks []permission) error {
	for _, p := range checks {
		err := s.check(ctx, subject, p)
		// In named groups the updater can only advance pins. A caller
		// authorized to deploy into the group can also make that edit.
		if err == errAccess && p.subresource == "pin" {
			p.subresource = "namespace"
			err = s.check(ctx, subject, p)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type specs = map[resources.ResourceID]map[string]any

// Omission and default select the same shared boundary. An isolated
// application's code may exercise editor grants, so only change it offline.
func applicationAccess(id resources.ResourceID, old, next map[string]any, verb string) (permission, error) {
	if old != nil && next != nil && !reflect.DeepEqual(old["namespace"], next["namespace"]) {
		return permission{}, errAccess
	}
	if id.Name == coreapi.PlatformName {
		return permission{id, verb, "platform"}, nil
	}
	spec := next
	if spec == nil {
		spec = old
	}
	if _, exists := spec["namespace"]; !exists || spec["namespace"] == coreapi.DefaultNamespace {
		return permission{}, nil
	}
	group, _ := spec["namespace"].(string)
	if group == "" || group == coreapi.IsolatedNamespace || !coreapi.ValidNamespace(group) {
		return permission{}, errAccess
	}
	access := permission{distribution.ID("Application", group), verb, "namespace"}
	if old != nil && next != nil && verb == "patch" {
		// Only the resulting pin change qualifies for the narrower grant.
		pinned := maps.Clone(old)
		pinned["version"], pinned["digest"] = next["version"], next["digest"]
		if digest, _ := next["digest"].(string); coreapi.Digest(digest) && reflect.DeepEqual(pinned, next) {
			access.subresource = "pin"
		}
	}
	return access, nil
}

// Validate the actual transition as well as the request. New side effects
// must be explicit operations, each with its own permission check.
func additional(before, after specs, ops []transactions.Operation) ([]permission, error) {
	var extra []permission
	seen := map[resources.ResourceID]bool{}
	for _, op := range ops {
		id := op.Identity()
		old, exists := before[id]
		next, remains := after[id]
		if seen[id] || exists != (op.Op != "create") || remains != (op.Op != "delete") {
			return nil, errAccess
		}
		seen[id] = true
		switch id.GroupKind() {
		case catalog.GroupKind{Group: coreapi.Group, Kind: "Cluster"}:
			// Only the workstation can move trust, repository or delegation boundaries.
			for _, field := range []string{"trust", "operator", "repository"} {
				if !reflect.DeepEqual(old[field], next[field]) {
					return nil, errAccess
				}
			}
		case catalog.GroupKind{Group: coreapi.Group, Kind: "Application"}:
			if check, err := applicationAccess(id, old, next, op.Op); err != nil {
				return nil, err
			} else if check.verb != "" {
				extra = append(extra, check)
			}
		case catalog.GroupKind{Group: updaterapi.Group, Kind: "UpdatePolicy"}:
			// Choosing an automatic track changes what code runs. Check both
			// sides so adding or removing targets requires the same authority.
			var delegates [2]bool
			for i, all := range []specs{before, after} {
				if all[id] == nil {
					continue
				}
				var policy updaterapi.UpdatePolicy
				if runtime.DefaultUnstructuredConverter.FromUnstructured(all[id], &policy) != nil {
					return nil, errAccess
				}
				delegates[i] = policy.AutomaticPlatform()
				if policy.Mode != "Automatic" {
					continue
				}
				for _, name := range policy.Applications {
					app := distribution.ID("Application", name)
					if all[app] == nil {
						return nil, errAccess
					}
					check, err := applicationAccess(app, nil, all[app], "patch")
					if err != nil {
						return nil, err
					}
					for _, p := range []permission{{app, "patch", ""}, check} {
						if p.verb != "" && !slices.Contains(extra, p) {
							extra = append(extra, p)
						}
					}
				}
			}
			// Only the workstation can delegate or withdraw platform publication.
			if delegates[0] != delegates[1] {
				return nil, errAccess
			}
		case catalog.GroupKind{Group: coreapi.Group, Kind: "Registry"}:
			// Publisher delegation is reviewed on the workstation. A Registry
			// edit grant must not retarget an approved API group.
			if !reflect.DeepEqual(old["apiGroups"], next["apiGroups"]) {
				return nil, errAccess
			}
			if platformRegistry(before, id.Name) || platformRegistry(after, id.Name) {
				extra = append(extra, permission{id, op.Op, "platform"})
			}
			if old["credential"] != nil || next["credential"] != nil {
				extra = append(extra, permission{id, op.Op, "credential"})
			}
		case catalog.GroupKind{Group: coreapi.Group, Kind: "Key"}:
			// Operator, SSH, Talos and recovery material stays under master control.
			if id.Name == "recovery-wireguard" || !delegableKey(old) || !delegableKey(next) ||
				exists && remains && old["type"] != next["type"] {
				return nil, errAccess
			}
		case catalog.GroupKind{Group: coreapi.Group, Kind: "Machine"}:
			if !reflect.DeepEqual(old["identity"], next["identity"]) {
				return nil, errAccess
			}
		}
	}
	for id, old := range before {
		if !seen[id] && !reflect.DeepEqual(old, after[id]) {
			return nil, errAccess
		}
	}
	for id := range after {
		if _, exists := before[id]; !exists && !seen[id] {
			return nil, errAccess
		}
	}
	return extra, nil
}

func delegableKey(spec map[string]any) bool {
	return spec == nil || spec["type"] == "registry" || spec["type"] == "wireguard"
}

func platformRegistry(all specs, name string) bool {
	app := all[distribution.ID("Application", coreapi.PlatformName)]
	pkg, _ := app["package"].(map[string]any)
	return pkg["registry"] == name
}
