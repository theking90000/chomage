package git_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/git"
	"github.com/theking90000/chomage/packages/machine"
	"github.com/theking90000/chomage/packages/resources/server"
)

func TestReconcileCommit(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-b", "main")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.invalid")
	file := filepath.Join(dir, "host.yaml")
	if err := os.WriteFile(file, []byte("apiVersion: chomage.dev/v1\nkind: Machine\nmetadata: {name: beacon}\nspec: {}"), 0600); err != nil {
		t.Fatal(err)
	}
	run("add", "host.yaml")
	run("commit", "-m", "Add machine")

	var host server.Reconciler
	defer host.Destroy()
	source := git.Reconciler{Dir: dir}
	root := base.WithEnvironment(t.Context(), compose.Sequential{machine.New(), &source})
	pass := func(want base.State) {
		t.Helper()
		if got, err := host.Reconcile(root); err != nil || got.State != want {
			t.Fatalf("want %v, got %+v, %v", want, got, err)
		}
	}
	pass(base.Pending)
	pass(base.Pending)
	run("rm", "host.yaml")
	pass(base.Converged)
	source.Commit = run("rev-parse", "HEAD")
	run("commit", "-m", "Remove last file")
	source.Dir = filepath.Join(t.TempDir(), "clone")
	run("clone", "--local", ".", source.Dir)
	pass(base.Converged)
	source.Commit = "HEAD"
	pass(base.Pending)
	pass(base.Converged)
}
