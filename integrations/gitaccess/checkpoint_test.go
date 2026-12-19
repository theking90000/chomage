package gitaccess

import (
	"bytes"
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

func accept(ctx context.Context, patch []byte) error { return ctx.Err() }

func gitText(t *testing.T, r Checkout, args ...string) string {
	t.Helper()
	v, err := r.text(t.Context(), args...)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func checkoutFiles(t *testing.T, r Checkout) intent.Files {
	t.Helper()
	files, err := intent.ReadFiles(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestCheckpointMergedStreams(t *testing.T) {
	r, c := local(t)
	const group = "nodes #1, apps.yaml"
	app := c.Applications["welcome"]
	neighbor, err := intent.Encode(intent.NewResource("Application", "neighbor", app))
	if err != nil {
		t.Fatal(err)
	}
	stream := append(checkoutFiles(t, r)["app-welcome.yaml"], []byte("---\n# retained\n")...)
	stream = append(stream, neighbor...)
	readme := []byte("Operator notes\r\n\x00\r\n")
	gitText(t, r, "mv", "app-welcome.yaml", group)
	for name, b := range map[string][]byte{group: stream, "README.md": readme} {
		if err := os.WriteFile(filepath.Join(r.dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	gitText(t, r, "add", "--all")
	gitText(t, r, "commit", "-m", "Group application documents")
	next := checkoutFiles(t, r)
	c, err = next.Draft()
	if err != nil {
		t.Fatal(err)
	}
	r, err = OpenCheckout(t.Context(), r.dir, c)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"user.name", "user.email"} {
		gitText(t, r, "config", "--unset", key)
	}
	gitText(t, r, "config", "user.useConfigOnly", "true")
	gitText(t, r, "config", "merge.autoStash", "true")
	gitText(t, r, "config", "branch.main.mergeOptions", "--squash")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "unused")
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	poison := filepath.Join(t.TempDir(), "index")
	t.Setenv("GIT_INDEX_FILE", poison)
	app.Values["message"] = "Second"
	if err := next.Put("Application", "welcome", "unused.yaml", app); err != nil {
		t.Fatal(err)
	}
	if err := next.Put("Application", "new", "arbitrary path/hello, world.yaml", app); err != nil {
		t.Fatal(err)
	}
	out, err := r.Commit(t.Context(), c, checkoutFiles(t, r), next, "Record recovery state", accept)
	if err != nil {
		t.Fatal(err)
	}
	if got := gitText(t, out, "log", "-1", "--format=%P %ae %ce %s"); got != r.commit+" bootstrap@chomage.invalid bootstrap@chomage.invalid Record recovery state" {
		t.Fatalf("unexpected checkpoint %s", got)
	}
	if got := checkoutFiles(t, out); !maps.EqualFunc(got, next, bytes.Equal) || !bytes.HasSuffix(got[group], neighbor) {
		t.Fatal("checkpoint changed a neighboring document or unrelated file")
	}
	if b, err := os.ReadFile(filepath.Join(r.dir, "README.md")); err != nil || !bytes.Equal(b, readme) ||
		gitText(t, out, "rev-parse", "HEAD:README.md") != gitText(t, out, "rev-parse", "HEAD^:README.md") {
		t.Fatal("README changed")
	}
	if _, err := os.Stat(poison); !os.IsNotExist(err) || gitText(t, out, "for-each-ref", "refs/remotes") != "" {
		t.Fatal("external index or tracking refs modified")
	}
	target, err := next.Draft()
	if err != nil {
		t.Fatal(err)
	}
	if again, err := out.Commit(t.Context(), target, next, next, "Already current", nil); err != nil || again != out {
		t.Fatal("identical checkpoint created a commit", err)
	}
	if _, err := r.Commit(t.Context(), target, next, next, "Stale checkout", accept); err == nil {
		t.Fatal("stale revision accepted")
	}
}

func TestCheckpointRefusesUnsafeInput(t *testing.T) {
	r, c := local(t)
	before := checkoutFiles(t, r)
	for _, test := range []string{"invalid", "delete", "rename", "redirect", "readme", "path", "collision", "cancelled", "empty"} {
		t.Run(test, func(t *testing.T) {
			next := maps.Clone(before)
			message := "Checkpoint"
			ctx := t.Context()
			switch test {
			case "invalid":
				next["bad.yaml"] = []byte("invalid")
			case "delete":
				delete(next, "app-welcome.yaml")
			case "rename":
				next[intent.RootFile] = bytes.Replace(next[intent.RootFile], []byte(c.Cluster.Name), []byte("another-cluster"), 1)
			case "redirect":
				next[intent.RootFile] = bytes.Replace(next[intent.RootFile], []byte("instance.git"), []byte("other.git"), 1)
			case "readme", "path", "collision":
				path := map[string]string{"readme": "README.md", "path": "../escape.yaml", "collision": intent.RootFile + "/extra.yaml"}[test]
				next[path], _ = intent.Encode(intent.NewResource("Application", "new", c.Applications["welcome"]))
			case "cancelled":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			case "empty":
				message = "  "
			}
			if _, err := r.Commit(ctx, c, before, next, message, accept); err == nil {
				t.Fatal("unsafe checkpoint accepted")
			}
			if err := r.Clean(t.Context(), c); err != nil {
				t.Fatal("refusal changed checkout", err)
			}
		})
	}
}

// beforeGit injects an action into a disposable fixture at a precise Git step.
func beforeGit(t *testing.T, command, action string) {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\nset -e\ncase \" $* \" in *' " + command + " '*) " + action + ";; esac\nexec \"$REAL_GIT\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REAL_GIT", realGit)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}

func TestCheckpointPreservesConcurrentEdits(t *testing.T) {
	for _, when := range []string{"staged", "commit-tree", "read-tree -u"} {
		t.Run(when, func(t *testing.T) {
			r, c := local(t)
			next := checkoutFiles(t, r)
			const file = "app-welcome.yaml"
			next[file] = append(next[file], []byte("# generated\n")...)
			gitText(t, r, "config", "merge.autoStash", "true")
			if when == "staged" {
				if err := os.WriteFile(filepath.Join(r.dir, file), []byte("operator edit\n"), 0600); err != nil {
					t.Fatal(err)
				}
				gitText(t, r, "add", file)
			} else {
				// Inject a competing edit immediately before commit creation or
				// immediately after the final clean check. No timing assumptions.
				beforeGit(t, when, "echo 'operator edit' > "+file)
			}
			if _, err := r.Commit(t.Context(), c, checkoutFiles(t, r), next, "Checkpoint", accept); err == nil {
				t.Fatal("concurrent change accepted")
			}
			if b, err := os.ReadFile(filepath.Join(r.dir, file)); err != nil || string(b) != "operator edit\n" ||
				gitText(t, r, "rev-parse", "HEAD") != r.commit || gitText(t, r, "stash", "list") != "" {
				t.Fatal("concurrent edit lost or local main advanced")
			}
			if when == "staged" && gitText(t, r, "show", ":"+file) != "operator edit" {
				t.Fatal("operator index changed")
			}
		})
	}
}

func TestTrackVerifiedPublication(t *testing.T) {
	r, c := local(t)
	ctx := t.Context()
	const ref = "refs/remotes/origin/main"
	if err := r.Track(ctx, ""); err != nil {
		t.Fatal(err)
	}
	next := checkoutFiles(t, r)
	next[intent.RootFile] = append(next[intent.RootFile], []byte("# checkpoint\n")...)
	out, err := r.Commit(ctx, c, checkoutFiles(t, r), next, "Checkpoint", accept)
	if err != nil {
		t.Fatal(err)
	}
	for _, previous := range []string{"", "HEAD", strings.Repeat("a", len(r.commit))} {
		if out.Track(ctx, previous) == nil || gitText(t, r, "rev-parse", ref) != r.commit {
			t.Fatal("unexpected tracking update")
		}
	}
	t.Run("concurrent fetch", func(t *testing.T) {
		other := gitText(t, r, "commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "Independent commit")
		beforeGit(t, "update-ref", "\"$REAL_GIT\" update-ref "+ref+" "+other)
		if out.Track(ctx, r.commit) == nil || gitText(t, r, "rev-parse", ref) != other {
			t.Fatal("concurrently fetched revision lost")
		}
	})
	gitText(t, r, "update-ref", ref, r.commit)
	for range 2 {
		if err := out.Track(ctx, r.commit); err != nil || gitText(t, r, "rev-parse", ref) != out.commit {
			t.Fatal("tracking update failed", err)
		}
	}
	gitText(t, r, "symbolic-ref", ref, "refs/heads/main")
	if r.Track(ctx, out.commit) == nil || gitText(t, r, "rev-parse", "HEAD") != out.commit {
		t.Fatal("tracking update followed a symbolic ref")
	}
	gitText(t, r, "symbolic-ref", ref, "refs/heads/missing")
	if r.Track(ctx, "") == nil || gitText(t, r, "symbolic-ref", ref) != "refs/heads/missing" {
		t.Fatal("dangling symbolic ref replaced")
	}
}

func TestResumePublicationOnlyFastForwardsTracking(t *testing.T) {
	r, c := local(t)
	ctx := t.Context()
	const ref = "refs/remotes/origin/main"
	if err := r.Track(ctx, ""); err != nil {
		t.Fatal(err)
	}
	step := func(previous Checkout) Checkout {
		files := checkoutFiles(t, previous)
		files[intent.RootFile] = append(files[intent.RootFile], []byte("# stage\n")...)
		next, err := previous.Commit(ctx, c, checkoutFiles(t, previous), files, "Continue installation", accept)
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	pushed := step(r)
	local := step(pushed)
	if ahead, e := local.ResumePublication(ctx, pushed.commit); e != nil || !ahead || gitText(t, r, "rev-parse", ref) != pushed.commit {
		t.Fatal("lost prior push while a local edit was queued", e)
	}
	for range 2 {
		if ahead, e := local.ResumePublication(ctx, local.commit); e != nil || ahead || gitText(t, r, "rev-parse", ref) != local.commit {
			t.Fatal("failed to resume", e)
		}
	}
	if _, e := local.ResumePublication(ctx, pushed.commit); e == nil {
		t.Fatal("rewound the tracking branch")
	}
	side := gitText(t, r, "commit-tree", "HEAD^{tree}", "-p", pushed.commit, "-m", "Other workstation")
	if _, e := local.ResumePublication(ctx, side); e == nil {
		t.Fatal("accepted remote divergence")
	}
	gitText(t, r, "update-ref", ref, side)
	if _, e := local.ResumePublication(ctx, local.commit); e == nil || gitText(t, r, "rev-parse", ref) != side || gitText(t, r, "rev-parse", "HEAD") != local.commit {
		t.Fatal("overwrote a separate fetch or local main")
	}
}
