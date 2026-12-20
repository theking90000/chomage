package main

import (
	"context"
	"testing"

	"github.com/theking90000/chomage/configuration/editor"
	auth "k8s.io/api/authentication/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type reviewer struct {
	client.Client
	status auth.TokenReviewStatus
}

func (r reviewer) Create(_ context.Context, obj client.Object, _ ...client.CreateOption) error {
	review := obj.(*auth.TokenReview)
	if len(review.Spec.Audiences) == 1 && review.Spec.Audiences[0] == namespace {
		review.Status = r.status
	}
	return nil
}

func TestEditorBoundary(t *testing.T) {
	status := auth.TokenReviewStatus{Authenticated: true, Audiences: []string{namespace}, User: auth.UserInfo{Username: "system:serviceaccount:chomage-editor:chomage-editor-client"}}
	allowed := func() bool {
		s := server{kube: reviewer{status: status}}
		return s.authorized(t.Context(), "Bearer token")
	}
	if !allowed() {
		t.Fatal("client refused")
	}
	status.Audiences = nil
	if allowed() {
		t.Fatal("accepted default API audience")
	}
	status.Audiences = []string{namespace}
	status.User.Username = "system:serviceaccount:chomage-apps:chomage-editor-client"
	if allowed() {
		t.Fatal("accepted workload identity")
	}
	id := editor.Identity{Kind: "Application", Name: "example"}
	ops := []editor.Operation{{Kind: id.Kind, Name: id.Name, Op: "delete"}}
	before := map[editor.Identity]map[string]any{id: {"version": "1.0.0"}, {Kind: "Application", Name: "chomage"}: {"version": "1.0.0"}}
	if permitted(before, map[editor.Identity]map[string]any{}, ops) {
		t.Fatal("allowed collateral platform deletion")
	}
	if editable(editor.Identity{Kind: "Key", Name: "example"}) || editable(editor.Identity{Kind: "Application", Name: "chomage"}) {
		t.Fatal("protected resource exposed")
	}
}
