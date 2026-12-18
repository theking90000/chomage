package gitaccess

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestReviewImmutableDiff(t *testing.T) {
	r, _ := local(t)
	ctx := t.Context()
	file := filepath.Join(r.dir, "app-welcome.yaml")
	before := r.commit
	for _, line := range []string{"# reviewed\n", "# escape\x1b[2J\n", "# bidi\u202e\n", "# erase\rnow\n"} {
		if err := os.WriteFile(file, []byte(line), 0600); err != nil {
			t.Fatal(err)
		}
		gitText(t, r, "add", "app-welcome.yaml")
		after := gitText(t, r, "write-tree")
		patch, err := Diff(ctx, r.dir, before, after)
		if line != "# reviewed\n" {
			if err == nil {
				t.Fatal("unsafe diff displayed")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		diff := exec.Command("git", "diff", "--cached", "--no-color")
		diff.Dir = r.dir
		want, e := diff.Output()
		if e != nil || !bytes.Equal(want, patch) {
			t.Fatal("modified patch", e)
		}
		gitText(t, r, "config", "diff.external", "false")
		if b, e := Diff(ctx, r.dir, before, after); e != nil || !bytes.Equal(b, patch) {
			t.Fatal("external driver", e)
		}
		if b, e := Diff(ctx, r.dir, after, after); e != nil || len(b) != 0 {
			t.Fatal("non-empty no-op", e)
		}
		if b, e := Diff(ctx, r.dir, "", after); e != nil || !bytes.Contains(b, []byte("new file mode 100644")) {
			t.Fatal("initial diff", e)
		}
	}
}
