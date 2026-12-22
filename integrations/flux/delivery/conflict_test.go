package delivery

import (
	"context"
	"errors"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	flux "github.com/theking90000/chomage/integrations/flux/resources"
	"github.com/theking90000/chomage/integrations/kubernetes"
)

func TestReadAllUsesOneCompleteList(t *testing.T) {
	_, f := fixture(t, "complete", false)
	objects := []kubernetes.Object{f.expected["Namespace//chomage-sync"], f.expected["Namespace//chomage-apps"]}
	first, second := f.live[key(objects[0])], f.live[key(objects[1])]
	delete(first, "apiVersion")
	delete(first, "kind")
	items := []obj{second, first}
	calls := 0
	k := client{request: func(_ context.Context, method, path string, _ []byte) ([]byte, error) {
		if method != "GET" || path != "/api/v1/namespaces" {
			return nil, errors.New("expected a namespace list")
		}
		calls++
		return encode(t, obj{"apiVersion": "v1", "kind": "NamespaceList", "metadata": obj{}, "items": items}), nil
	}}
	live, err := k.readAll(t.Context(), objects)
	must(t, err)
	if calls != 1 || !sameObject(objects[0], live[0]) || !sameObject(objects[1], live[1]) {
		t.Fatal("expected one list mapped back to desired order")
	}
	items = append(items, first)
	if _, err := k.readAll(t.Context(), objects); err == nil {
		t.Fatal("accepted duplicate namespace")
	}
}

func TestRoleCreateReobservesBeforeRetry(t *testing.T) {
	for _, test := range []struct {
		name          string
		posts, writes int
	}{
		{"disconnected", 2, 1},
		{"persistent failure", 2, 0},
		{"lost response", 1, 1},
		{"revision changed", 1, 0},
		{"forbidden", 1, 0},
		{"throttled", 1, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			k, f := fixture(t, "empty", false)
			for _, o := range k.desired() {
				if o.Kind == "Namespace" || o.Kind == "ServiceAccount" {
					f.live[key(o)] = serverObject(t, o)
				}
			}
			changes, err := k.inspectAll(t.Context(), k.desired())
			must(t, err)
			if key(changes[0].object) != baseRole {
				t.Fatal("expected the missing reconciler Role")
			}
			posts := 0
			k.verifyRevision = func(context.Context) error {
				if posts > 0 && test.name == "revision changed" {
					return errors.New("main changed")
				}
				return nil
			}
			k.request = func(ctx context.Context, method, path string, b []byte) ([]byte, error) {
				if method != "POST" {
					return f.run(ctx, method, path, b)
				}
				posts++
				switch test.name {
				case "throttled":
					return nil, apierrors.NewTooManyRequests("throttled", 2)
				case "forbidden":
					return nil, errors.New("Forbidden")
				case "lost response":
					_, err := f.run(ctx, method, path, b)
					must(t, err)
				case "disconnected":
					if posts == 2 {
						return f.run(ctx, method, path, b)
					}
				}
				return nil, errRequest
			}
			err = k.apply(t.Context(), changes[0])
			if posts != test.posts || len(f.writes) != test.writes || (err == nil) != (test.name == "disconnected") {
				t.Fatalf("posts=%d writes=%d error=%v", posts, len(f.writes), err)
			}
		})
	}
}

func TestUpgradeOnlyWaitsOnReads(t *testing.T) {
	k, f, a := staged(t)
	must(t, k.awaitSources(t.Context(), a))
	delete(f.live[gitRepo], "status")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	k.request = func(ctx context.Context, method, path string, b []byte) ([]byte, error) {
		data, err := f.run(ctx, method, path, b)
		if strings.Contains(path, "/gitrepositories/") {
			cancel()
		}
		return data, err
	}
	if !errors.Is(k.awaitSources(ctx, a), context.Canceled) || len(f.writes) != 0 {
		t.Fatal("interrupted source check wrote to the cluster")
	}
}

func TestFinalGitAndClusterChecks(t *testing.T) {
	for _, test := range []string{"missing", "remote", "identity"} {
		t.Run(test, func(t *testing.T) {
			k, f, a := staged(t)
			switch test {
			case "missing":
				k.verifyRevision = nil
			case "remote":
				k.verifyRevision = func(context.Context) error { return errors.New("main changed") }
			case "identity":
				k.verifyRevision = func(context.Context) error { delete(f.live, "Namespace//kube-system"); return nil }
			}
			if err := k.apply(t.Context(), a); err == nil || len(f.writes) != 0 {
				t.Fatal("published despite missing proof")
			}
		})
	}
}

func TestCoreModeCannotForgetAuthority(t *testing.T) {
	k, f := fixture(t, "core", false)
	f.live[helmRepo] = serverObject(t, f.expected[helmRepo])
	if _, err := k.inspectAll(t.Context(), k.desired()); err == nil {
		t.Fatal("ignored Helm repository")
	}
}

func TestRejectGrantOfChangedRole(t *testing.T) {
	for _, id := range []string{baseRole, "ServiceAccount/chomage-sync/chomage-reconcile"} {
		k, f, grant := staged(t)
		delete(child(child(f.live[id], "metadata"), "labels"), flux.OwnerLabel)
		if err := k.apply(t.Context(), grant); err == nil || len(f.writes) != 0 {
			t.Fatal("granted access to a changed identity")
		}
	}
}

func TestRefuseChangedCreateEvenAfterConsent(t *testing.T) {
	k, f := fixture(t, "empty", false)
	changes, err := k.inspectAll(t.Context(), k.desired())
	must(t, err)
	forged := changes[0]
	forged.object.Metadata.Labels[flux.OwnerLabel] = "other"
	if err := k.apply(t.Context(), forged); err == nil || len(f.writes) != 0 {
		t.Fatal("created a changed object")
	}
	changes, err = k.inspectAll(t.Context(), k.desired())
	must(t, err)
	id := key(changes[0].object)
	f.live[id] = serverObject(t, f.expected[id])
	if err := k.apply(t.Context(), changes[0]); err == nil || len(f.writes) != 0 {
		t.Fatal("silently adopted a concurrent creation")
	}
}

func TestOwnedTimingPatchRemainsNarrow(t *testing.T) {
	const annotation = "inventory.example.com/team"
	for _, id := range []string{gitRepo, kustomization} {
		t.Run(id, func(t *testing.T) {
			k, f := fixture(t, "complete", true)
			child(f.live[id], "metadata")["annotations"] = obj{annotation: "platform"}
			converged := func() {
				t.Helper()
				changes, err := k.inspectAll(t.Context(), k.desired())
				must(t, err)
				if len(changes) != 0 || field(f.live[id], "metadata", "annotations", annotation) != "platform" {
					t.Fatal("unrelated annotation caused drift or was lost")
				}
			}
			converged()
			child(f.live[id], "spec")["interval"] = "2m0s"
			changes, err := k.inspectAll(t.Context(), k.desired())
			must(t, err)
			if len(changes) != 1 || changes[0].upgrade || changes[0].create {
				t.Fatal("wrong timing repair")
			}
			must(t, k.apply(t.Context(), changes[0]))
			converged()
			if len(f.writes) != 1 || f.writes[0] != "patch "+id {
				t.Fatal("unexpected repair scope")
			}
		})
	}
}

func TestUntrustedReadOrWriteResponse(t *testing.T) {
	k, f := fixture(t, "complete", false)
	child(f.live[gitRepo], "spec")["provider"] = "github"
	if _, err := k.inspectAll(t.Context(), k.desired()); err == nil {
		t.Fatal("wrong provider")
	}
}
