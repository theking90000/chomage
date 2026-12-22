package gitaccess

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/distribution"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
)

func writeLocal(t *testing.T, r Checkout, name string, b []byte) {
	t.Helper()
	path := filepath.Join(r.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCommitMixedEdits(t *testing.T) {
	for _, staged := range []bool{false, true} {
		t.Run(map[bool]string{true: "staged", false: "unstaged"}[staged], func(t *testing.T) {
			ctx := t.Context()
			r, c := local(t)
			old := checkoutFiles(t, r)
			writeLocal(t, r, instance.RootFile, append(old[instance.RootFile], []byte("# operator edit\n")...))
			writeLocal(t, r, "nodes/primary.yaml", old["machine-beacon.yaml"])
			for _, name := range []string{"machine-beacon.yaml", "app-welcome.yaml"} {
				if err := os.Remove(filepath.Join(r.dir, name)); err != nil {
					t.Fatal(err)
				}
			}
			added, err := resources.Encode(distribution.NewResource("Application", "manual", c.Applications["welcome"]))
			if err != nil {
				t.Fatal(err)
			}
			writeLocal(t, r, "manual.yaml", added)
			if staged {
				gitText(t, r, "add", "-A")
			}
			original := checkoutFiles(t, r)
			current, err := instance.Draft(original)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := OpenCheckout(ctx, r.dir, current); err == nil {
				t.Fatal("edits passed the clean checkout gate")
			}
			r, err = OpenEditable(ctx, r.dir, current)
			if err != nil {
				t.Fatal(err)
			}
			next := maps.Clone(original)
			next[instance.RootFile] = bytes.Join([][]byte{original[instance.RootFile], []byte("# generated\n")}, nil)
			if err = instance.Put(next, "Application", "generated", "additional/app.yaml", c.Applications["welcome"]); err != nil {
				t.Fatal(err)
			}
			calls := 0
			var shown []byte
			out, err := r.Commit(ctx, current, original, next, "Record changes", func(ctx context.Context, patch []byte) error {
				calls++
				shown = bytes.Clone(patch)
				if gitText(t, r, "rev-parse", "HEAD") != r.commit || !maps.EqualFunc(original, checkoutFiles(t, r), bytes.Equal) {
					t.Fatal("changed the checkout before consent")
				}
				return ctx.Err()
			})
			if err != nil {
				t.Fatal(err)
			}
			actual, err := Diff(ctx, r.dir, r.commit, out.commit)
			if err != nil || calls != 1 || !bytes.Equal(actual, shown) || !bytes.Contains(shown, []byte("+# operator edit")) || !bytes.Contains(shown, []byte("+# generated")) {
				t.Fatal("displayed patch differs from approved content", err)
			}
			target, err := instance.Draft(next)
			if err != nil || out.Clean(ctx, target) != nil || !maps.EqualFunc(next, checkoutFiles(t, out), bytes.Equal) || gitText(t, out, "rev-parse", "HEAD^") != r.commit {
				t.Fatal("one complete clean commit expected", err)
			}
		})
	}
}

func TestDeclinePreservesEntireCheckout(t *testing.T) {
	ctx := t.Context()
	r, c := local(t)
	edited := append(checkoutFiles(t, r)[instance.RootFile], []byte("# manual\n")...)
	writeLocal(t, r, instance.RootFile, edited)
	gitText(t, r, "add", instance.RootFile)
	r, err := OpenEditable(ctx, r.dir, c)
	if err != nil {
		t.Fatal(err)
	}
	files := checkoutFiles(t, r)
	index := func() []byte {
		b, err := os.ReadFile(filepath.Join(r.dir, ".git", "index"))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	before := index()
	marker := filepath.Join(t.TempDir(), "committed")
	t.Setenv("COMMIT_MARKER", marker)
	beforeGit(t, "commit-tree", "touch \"$COMMIT_MARKER\"")
	declined := errors.New("declined")
	if _, err := r.Commit(ctx, c, files, files, "Review my YAML", func(context.Context, []byte) error { return declined }); !errors.Is(err, declined) {
		t.Fatal("expected decline", err)
	}
	if _, err := r.Commit(ctx, c, files, files, "Review my YAML", nil); err == nil {
		t.Fatal("published local edits without a review")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) || !bytes.Equal(before, index()) || gitText(t, r, "rev-parse", "HEAD") != r.commit ||
		!maps.EqualFunc(files, checkoutFiles(t, r), bytes.Equal) {
		t.Fatal("changed the checkout before approval")
	}
	out, err := r.Commit(ctx, c, files, files, "Review my YAML", accept)
	if err != nil || out.commit == r.commit || out.Clean(ctx, c) != nil {
		t.Fatal("could not commit manual changes alone", err)
	}
}
