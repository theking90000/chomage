package delivery

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/applications/flux"
)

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
	} {
		t.Run(test.name, func(t *testing.T) {
			k, f := fixture(t, "empty", true, "")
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
			k.command = func(ctx context.Context, b []byte, args ...string) ([]byte, error) {
				if args[0] != "create" {
					return f.run(ctx, b, args...)
				}
				posts++
				switch test.name {
				case "forbidden":
					return nil, requestError([]byte("Forbidden sensitive-content"))
				case "lost response":
					_, err := f.run(ctx, b, args...)
					must(t, err)
				case "disconnected":
					if posts == 2 {
						return f.run(ctx, b, args...)
					}
				}
				return nil, requestError([]byte("EOF sensitive-content"))
			}
			err = k.apply(t.Context(), changes[0])
			if posts != test.posts || len(f.writes) != test.writes || (err == nil) != (test.name == "disconnected") {
				t.Fatalf("posts=%d writes=%d error=%v", posts, len(f.writes), err)
			}
			if err != nil && strings.Contains(err.Error(), "sensitive-content") {
				t.Fatal("leaked kubectl stderr")
			}
		})
	}
}

func TestUpgradeOnlyWaitsOnReads(t *testing.T) {
	k, f, a := staged(t)
	must(t, k.awaitSources(t.Context(), a))
	delete(f.live[helmRepo], "status")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	k.command = func(ctx context.Context, b []byte, args ...string) ([]byte, error) {
		data, err := f.run(ctx, b, args...)
		if slices.Contains(args, "helmrepository.source.toolkit.fluxcd.io") {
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
	for _, id := range []string{releaseSA, releaseRole, releaseBinding, helmRepo} {
		k, f := fixture(t, "core", true, "")
		f.live[id] = serverObject(t, f.expected[id])
		if _, err := k.inspectAll(t.Context(), k.desired()); err == nil {
			t.Fatal("ignored Helm object", id)
		}
	}
}

func TestRejectGrantOfChangedRole(t *testing.T) {
	for _, id := range []string{releaseRole, releaseSA} {
		k, f := fixture(t, "core", true, oci)
		changes, err := k.inspectAll(t.Context(), k.desired())
		must(t, err)
		must(t, k.authorize(false, changes, nil, agree))
		for _, a := range changes[:2] {
			must(t, k.apply(t.Context(), a))
		}
		delete(child(child(f.live[id], "metadata"), "labels"), flux.OwnerLabel)
		if err := k.apply(t.Context(), changes[2]); err == nil || len(f.writes) != 2 {
			t.Fatal("bound a changed release identity")
		}
	}
}

func TestRefuseChangedCreateEvenAfterConsent(t *testing.T) {
	k, f := fixture(t, "empty", true, oci)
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
	k, f := fixture(t, "complete", true, oci)
	child(f.live[kustomization], "spec")["interval"] = "2m0s"
	changes, err := k.inspectAll(t.Context(), k.desired())
	must(t, err)
	if len(changes) != 1 || changes[0].upgrade || changes[0].create {
		t.Fatal("wrong timing repair")
	}
	must(t, k.apply(t.Context(), changes[0]))
	if len(f.writes) != 1 || f.writes[0] != "patch "+kustomization {
		t.Fatal("unexpected repair scope")
	}
}

func TestUntrustedReadOrWriteResponse(t *testing.T) {
	k, f := fixture(t, "complete", true, oci)
	child(f.live[helmRepo], "spec")["type"] = "default"
	if _, err := k.inspectAll(t.Context(), k.desired()); err == nil {
		t.Fatal("wrong provider")
	}
	var buf bounded
	if _, err := buf.Write(make([]byte, 4<<20+1)); err == nil || buf.b.Len() != 0 {
		t.Fatal("unbounded output")
	}
}
