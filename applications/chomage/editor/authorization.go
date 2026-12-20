package main

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"

	"github.com/theking90000/chomage/configuration/editor"
	"github.com/theking90000/chomage/configuration/intent"
	auth "k8s.io/api/authentication/v1"
	authz "k8s.io/api/authorization/v1"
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
	id                editor.Identity
	verb, subresource string
}

func (s *server) check(ctx context.Context, subject authz.SubjectAccessReviewSpec, p permission) error {
	resource := intent.ResourceName(p.id.Kind)
	if resource == "" {
		return errAccess
	}
	// Grants live with the calling workload. The request never chooses the
	// namespace in which Kubernetes evaluates its permissions.
	identity, ok := strings.CutPrefix(subject.User, "system:serviceaccount:")
	space, account, found := strings.Cut(identity, ":")
	if !ok || !found || space == "" || account == "" || strings.Contains(account, ":") {
		return errAccess
	}
	subject.ResourceAttributes = &authz.ResourceAttributes{
		Namespace: space, Group: intent.EditorGroup, Version: "v1", Verb: p.verb,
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

// An aggregate list checks each kind once, even when it has no declarations.
// A named read never inherits list authorization or discloses a denied name.
type visibility struct {
	kinds      map[string]bool
	ciphertext bool
}

func (s *server) reads(ctx context.Context, subject authz.SubjectAccessReviewSpec, id editor.Identity) (visibility, error) {
	view := visibility{kinds: map[string]bool{}}
	if id.Kind != "" {
		verb := "list"
		if id.Name != "" {
			verb = "get"
		}
		if err := s.check(ctx, subject, permission{id, verb, ""}); err != nil {
			return view, err
		}
		view.kinds[id.Kind] = true
		if id.Kind == "Key" && id.Name != "" {
			err := s.check(ctx, subject, permission{id, "get", "ciphertext"})
			if err == errReview {
				return view, err
			}
			view.ciphertext = err == nil
		}
	} else {
		for _, kind := range intent.ResourceKinds() {
			err := s.check(ctx, subject, permission{editor.Identity{Kind: kind.Kind}, "list", ""})
			if err == errReview {
				return view, err
			}
			if err == nil {
				view.kinds[kind.Kind] = true
			}
		}
	}
	if len(view.kinds) == 0 {
		return view, errAccess
	}
	return view, nil
}

func requested(ops []editor.Operation) ([]permission, error) {
	if len(ops) == 0 || len(ops) > intent.MaxFiles {
		return nil, errAccess
	}
	var checks []permission
	for _, op := range ops {
		id := editor.Identity{Kind: op.Kind, Name: op.Name}
		if !intent.Name(id.Name) || intent.ResourceName(id.Kind) == "" {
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

func (s *server) require(ctx context.Context, subject authz.SubjectAccessReviewSpec, checks []permission) error {
	for _, p := range checks {
		if err := s.check(ctx, subject, p); err != nil {
			return err
		}
	}
	return nil
}

type specs = map[editor.Identity]map[string]any

// Validate the actual transition as well as the request. New side effects
// must be explicit operations, each with its own permission check.
func additional(before, after specs, ops []editor.Operation) ([]permission, error) {
	var extra []permission
	seen := map[editor.Identity]bool{}
	for _, op := range ops {
		id := editor.Identity{Kind: op.Kind, Name: op.Name}
		old, exists := before[id]
		next, remains := after[id]
		if seen[id] || exists != (op.Op != "create") || remains != (op.Op != "delete") {
			return nil, errAccess
		}
		seen[id] = true
		switch id.Kind {
		case "Cluster":
			// Only the workstation can move trust, repository or delegation boundaries.
			for _, field := range []string{"trust", "operator", "repository", "syncNamespace", "workloadNamespace", "registry", "charts"} {
				if !reflect.DeepEqual(old[field], next[field]) {
					return nil, errAccess
				}
			}
		case "Application":
			if id.Name == intent.PlatformName {
				extra = append(extra, permission{id, op.Op, "platform"})
			}
		case "Registry":
			if platformRegistry(before, id.Name) || platformRegistry(after, id.Name) {
				extra = append(extra, permission{id, op.Op, "platform"})
			}
			if old["credential"] != nil || next["credential"] != nil {
				extra = append(extra, permission{id, op.Op, "credential"})
			}
		case "Key":
			// Operator, SSH, Talos and recovery material stays under master control.
			if id.Name == "recovery-wireguard" || !delegableKey(old) || !delegableKey(next) ||
				exists && remains && old["type"] != next["type"] {
				return nil, errAccess
			}
		case "Machine":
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
	app := all[editor.Identity{Kind: "Application", Name: intent.PlatformName}]
	pkg, _ := app["package"].(map[string]any)
	if pkg["registry"] == name {
		return true
	}
	for id, spec := range all {
		if id.Kind == "Cluster" && spec["registry"] == name {
			return true
		}
	}
	return false
}
