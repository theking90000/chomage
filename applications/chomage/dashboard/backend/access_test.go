package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mounted(t *testing.T, writer bool) (*dashboard, map[string]string) {
	t.Helper()
	dir := t.TempDir()
	put(t, dir, "binding/kustomization", []byte("sync/chomage"))
	hostKey := project(t, filepath.Join(dir, "reader"), nil)
	if writer {
		project(t, filepath.Join(dir, "writer"), hostKey)
	}
	api := replies()
	p := platform{dir, func() (kubeReader, error) { return fakeClient(t, api), nil }}
	return newDashboard(options{platform: p}, nil), api
}

func TestOnlyLiveBindingGrantsRepositoryAccess(t *testing.T) {
	for _, ref := range []string{"", "chomage", "sync/", "../main", "sync/chomage/other", "sync/chomage\n", "sync/..", "sync/*", "sync/%2f"} {
		if _, _, err := fakeClient(t, nil).binding(t.Context(), ref); !errors.Is(err, errBinding) {
			t.Fatal("unsafe binding path")
		}
	}
	for _, tc := range []struct{ name, path, from, to string }{
		{"different repository", sourcePath, sampleRepo, "ssh://git@git.example.invalid/platform/other.git"},
		{"other namespace", syncPath, `"sourceRef":{`, `"sourceRef":{"namespace":"other",`},
		{"other source", syncPath, `"sourceRef":{"name":"chomage"`, `"sourceRef":{"name":"other"`},
		{"other group", syncPath, `"sourceRef":{`, `"sourceRef":{"apiVersion":"other/v1",`},
		{"other source kind", syncPath, "GitRepository", "OCIRepository"},
		{"remote target", syncPath, `"spec":{`, `"spec":{"kubeConfig":{},`},
		{"proxy", sourcePath, `"spec":{`, `"spec":{"proxySecretRef":{"name":"proxy"},`},
		{"submodules", sourcePath, `"spec":{`, `"spec":{"recurseSubmodules":true,`},
		{"additional source", sourcePath, `"spec":{`, `"spec":{"include":[{}],`},
		{"missing namespace", syncPath, `"targetNamespace":"apps"`, `"targetNamespace":""`},
		{"target traversal", syncPath, `"targetNamespace":"apps"`, `"targetNamespace":"../other"`},
		{"non canonical", sourcePath, sampleRepo, "https://git.example.invalid/platform/instance.git"},
		{"other branch", sourcePath, `"branch":"main"`, `"branch":"alt"`},
		{"mixed ref", sourcePath, `"branch":"main"`, `"branch":"main","tag":"old"`},
		{"suspended", sourcePath, `"spec":{`, `"spec":{"suspend":true,`},
		{"terminating", syncPath, `"metadata":{`, `"metadata":{"deletionTimestamp":"now",`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, api := mounted(t, true)
			before := api[tc.path]
			api[tc.path] = strings.Replace(before, tc.from, tc.to, 1)
			if api[tc.path] == before {
				t.Fatal("test did not change fixture")
			}
			if tc.path == syncPath {
				delete(api, sourcePath)
			} // Must reject before following a reference.
			response(t, d, request("GET", "/api/state", "", nil), http.StatusServiceUnavailable)
		})
	}
	for _, path := range []string{syncPath, sourcePath} {
		for _, issue := range []string{"redirect", "denied", "offline", "malformed"} {
			d, api := mounted(t, false)
			api[path] = issue
			response(t, d, request("GET", "/api/state", "", nil), 503)
		}
	}
}

func rotateKey(t *testing.T, dir string, key []byte) {
	t.Helper()
	put(t, dir, "incoming", key)
	if err := os.Rename(filepath.Join(dir, "incoming"), filepath.Join(dir, "identity")); err != nil {
		t.Fatal(err)
	}
}

func TestWriterProjectionMustBeDistinctAndPinned(t *testing.T) {
	for _, tc := range []string{"absent", "same-key", "other-host", "other-repository", "expired"} {
		t.Run(tc, func(t *testing.T) {
			d, _ := mounted(t, tc != "absent")
			root := d.opt.platform.dir
			writer := filepath.Join(root, "writer", "..version")
			switch tc {
			case "same-key":
				key, err := os.ReadFile(filepath.Join(root, "reader", "identity"))
				if err != nil {
					t.Fatal(err)
				}
				rotateKey(t, writer, key)
			case "other-host":
				other := project(t, t.TempDir(), nil)
				put(t, writer, "known_hosts", append([]byte("git.example.invalid "), other...))
			case "other-repository":
				put(t, writer, "repository", []byte(sampleRepo+".other"))
			case "expired":
				rotateKey(t, writer, []byte("revoked"))
			}
			a, err := d.resolve(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer a.close()
			if a.token != "" || a.writer.public != "" || a.git.reader.public == "" {
				t.Fatal("expected read-only access")
			}
			edit := post(editRequest{strings.Repeat("a", 40), appFile, "test", "Check access"})
			edit.Header.Set("X-Chomage-CSRF", d.token)
			response(t, d, edit, 403)
		})
	}
}

func TestReviewInvalidatedBeforePush(t *testing.T) {
	for _, tc := range []string{"removed-writer", "changed-source", "changed-target", "binding-replaced", "rbac-revoked", "reader-revoked"} {
		t.Run(tc, func(t *testing.T) {
			d, api := mounted(t, true)
			ctx := t.Context()
			a, err := d.resolve(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer a.close()
			if a.token == "" || a.token == d.token || a.git.reader.public == a.writer.public {
				t.Fatal("missing separate writer grant")
			}
			api[sourcePath] = strings.Replace(api[sourcePath], strings.Repeat("a", 40), strings.Repeat("d", 40), 1)
			if a.recheck(ctx, d) != nil || a.live.Desired != strings.Repeat("d", 40) {
				t.Fatal("ordinary Flux status changes invalidated a grant")
			}
			switch tc {
			case "removed-writer":
				if err := os.Rename(filepath.Join(d.opt.platform.dir, "writer"), filepath.Join(d.opt.platform.dir, "removed")); err != nil {
					t.Fatal(err)
				}
			case "changed-source":
				api[sourcePath] = strings.Replace(api[sourcePath], `"generation":2`, `"generation":3`, 1)
			case "changed-target":
				api[syncPath] = strings.Replace(api[syncPath], `"targetNamespace":"apps"`, `"targetNamespace":"another"`, 1)
			case "binding-replaced":
				api[syncPath] = strings.Replace(api[syncPath], "sync-id", "different-id", 1)
			case "rbac-revoked":
				api[syncPath] = "denied"
			case "reader-revoked":
				rotateKey(t, filepath.Join(d.opt.platform.dir, "reader", "..version"), []byte("revoked"))
			}
			// A bad grant must stop the push before staging the writer key. The
			// synthetic session has neither a real Git repo nor an SSH environment.
			s := gitSession{dir: t.TempDir(), remote: sampleRepo, writer: a.writer, recheck: func(ctx context.Context) error { return a.recheck(ctx, d) }}
			if !errors.Is(s.push(ctx, strings.Repeat("a", 40)), errBinding) {
				t.Fatal("revoked writer reached Git")
			}
			edit := post(editRequest{strings.Repeat("a", 40), appFile, "test", "Check access"})
			edit.Header.Set("X-Chomage-CSRF", a.token)
			status := 403
			if tc == "rbac-revoked" || tc == "reader-revoked" {
				status = 503
			}
			response(t, d, edit, status)
		})
	}
}

func TestAtomicCredentialProjection(t *testing.T) {
	d, _ := mounted(t, true)
	root := d.opt.platform.dir
	// A mismatched top-level file must never supplement the active projection.
	if err := os.Rename(filepath.Join(root, "reader", "..version", "repository"), filepath.Join(root, "reader", "repository")); err != nil {
		t.Fatal(err)
	}
	if _, err := d.resolve(t.Context()); !errors.Is(err, errBinding) {
		t.Fatal("mixed files from different projection versions")
	}
}
