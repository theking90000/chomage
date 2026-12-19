package scaffold

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/internal/review"
)

const httpsRepo = "https://git.example.org/team/lab.git"
const sshRepo = "ssh://git@git.example.org/team/lab.git"

type fixture struct {
	root, dir, remote string
	out, diagnostics  bytes.Buffer
}

// Only the test wrapper can redirect the fictional HTTPS remote to a local
// bare repository. Forbid all network transports even on a failed rewrite.
func fresh(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{root: root, dir: filepath.Join(root, "workshop"), remote: filepath.Join(root, "server.git")}
	t.Setenv("HOME", root)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test Operator")
	t.Setenv("GIT_COMMITTER_NAME", "Test Operator")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.org")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.org")
	t.Setenv("SCAFFOLD_TEST_REMOTE", f.remote)
	t.Setenv("SCAFFOLD_TEST_GIT", realGit)
	t.Setenv("SCAFFOLD_TEST_LOG", filepath.Join(root, "transport.log"))
	script := `#!/bin/sh
set -eu
case " $* " in
 *" ls-remote "*|*" push "*)
  echo "$*" >> "$SCAFFOLD_TEST_LOG"
  set -- -c "url.$SCAFFOLD_TEST_REMOTE.insteadOf=https://git.example.org/team/lab.git" "$@"
  ;;
esac
exec "$SCAFFOLD_TEST_GIT" -c protocol.allow=never -c protocol.file.allow=always "$@"
`
	if err = os.WriteFile(filepath.Join(root, "git"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root+":"+os.Getenv("PATH"))
	return f
}

func (f *fixture) run(t *testing.T, answers string, args ...string) error {
	t.Helper()
	return Initialize(t.Context(), args, strings.NewReader(answers), &f.out, &f.diagnostics)
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Env = gitEnv()
	cmd.Dir = dir
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v, %s", args[0], err, b)
	}
	return strings.TrimSpace(string(b))
}
func (f *fixture) assertOffline(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(f.root, "transport.log")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected remote operation")
	}
}

// Compare the displayed bytes with an independent rendering of the actual
// commit, including every armor line in the encrypted Key resources.
func (f *fixture) reviewed(t *testing.T, question string) string {
	t.Helper()
	patch := git(t, f.dir, "show", "--format=", "--no-color", "--no-ext-diff", "--no-textconv", "--text", "HEAD", "--") + "\n"
	notes, ok := strings.CutPrefix(f.out.String(), patch)
	if !ok || !strings.Contains(notes, question+" [y/N] ") || strings.Count(notes, "[y/N]") != 1 {
		t.Fatal("expected the complete committed patch followed by one review")
	}
	if privateMarker(f.out.Bytes()) || privateMarker(f.diagnostics.Bytes()) {
		t.Fatal("disclosed a credential in the review")
	}
	return notes
}

func TestInitialCommitIdentity(t *testing.T) {
	const fallback = "Chomage bootstrap <bootstrap@chomage.invalid>"
	const operator = "Ada Example <ada@example.org>"
	const config = "[user]\n\tname = Ada Example\n\temail = ada@example.org\n\tuseConfigOnly = true\n"
	for _, tt := range []struct {
		name, global, author, committer string
	}{
		{"empty home", "", fallback, fallback},
		{"explicit only", "[user]\n\tuseConfigOnly = true\n", fallback, fallback},
		{"partial config", "[user]\n\tname = Incomplete\n", fallback, fallback},
		{"blank email", "[user]\n\tname = Incomplete\n\temail =\n", fallback, fallback},
		{"blank name", "[user]\n\tname =\n\temail = ada@example.org\n", fallback, fallback},
		{"configured", config, operator, operator},
		{"author override", "", "Author <author@example.org>", fallback},
		{"committer override", config, operator, "Committer <committer@example.org>"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := fresh(t)
			global := filepath.Join(f.root, ".gitconfig")
			t.Setenv("GIT_CONFIG_GLOBAL", global)
			t.Setenv("EMAIL", "implicit@example.org")
			for _, name := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
				// fresh already registered cleanup for each variable.
				if err := os.Unsetenv(name); err != nil {
					t.Fatal(err)
				}
			}
			if tt.global != "" {
				if err := os.WriteFile(global, []byte(tt.global), 0600); err != nil {
					t.Fatal(err)
				}
			}
			switch tt.name {
			case "author override":
				t.Setenv("GIT_AUTHOR_NAME", "Author")
				t.Setenv("GIT_AUTHOR_EMAIL", "author@example.org")
			case "committer override":
				t.Setenv("GIT_COMMITTER_NAME", "Committer")
				t.Setenv("GIT_COMMITTER_EMAIL", "committer@example.org")
			}
			before := gitEnv()
			if err := f.run(t, "", f.dir, "--non-interactive", "--no-push"); err != nil {
				t.Fatal(err)
			}
			f.assertOffline(t)
			got := git(t, f.dir, "log", "-1", "--format=%an <%ae>%n%cn <%ce>", "main")
			if got != tt.author+"\n"+tt.committer {
				t.Fatal("unexpected author or committer")
			}
			data, err := os.ReadFile(global)
			if tt.global == "" && !errors.Is(err, os.ErrNotExist) || string(data) != tt.global {
				t.Fatal("changed the operator's Git configuration")
			}
			if strings.Contains(git(t, f.dir, "config", "--local", "--list"), "user.") || !slices.Equal(before, gitEnv()) {
				t.Fatal("persisted an identity in the checkout or process environment")
			}
		})
	}
}

func TestLocalInitCreatesDraft(t *testing.T) {
	f := fresh(t)
	if err := f.run(t, "", "--non-interactive", f.dir); err != nil {
		t.Fatal(err)
	}
	f.assertOffline(t)
	if got := git(t, f.dir, "status", "--short"); got != "" {
		t.Fatal(got)
	}
	if git(t, f.dir, "branch", "--show-current") != "main" || git(t, f.dir, "rev-list", "--count", "HEAD") != "1" {
		t.Fatal("invalid initial branch or history")
	}
	files, err := intent.ReadFiles(filepath.Join(f.dir, intent.RootFile))
	if err != nil {
		t.Fatal(err)
	}
	c, err := files.Draft()
	if err != nil {
		t.Fatal(err)
	}
	if c.Cluster.Name != "workshop" || len(c.Machines) != 0 || c.GitOps != nil {
		t.Fatal("invalid template")
	}
	if _, err := os.Lstat(filepath.Join(f.dir, "deploy")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a local-only draft does not configure Flux")
	}
	if _, err = files.Compile(); err == nil {
		t.Fatal("an unconfigured template cannot become operational")
	}
	head := git(t, f.dir, "rev-parse", "HEAD")
	if err = f.run(t, "", f.dir, "--non-interactive"); err == nil {
		t.Fatal("unexpected reinitialization")
	}
	if git(t, f.dir, "rev-parse", "HEAD") != head || git(t, f.dir, "status", "--short") != "" {
		t.Fatal("modified nonempty target")
	}
}
func TestEmptyClone(t *testing.T) {
	f := fresh(t)
	git(t, f.root, "init", "--bare", "-b", "master", f.remote)
	git(t, f.root, "clone", f.remote, f.dir)
	git(t, f.dir, "remote", "set-url", "origin", httpsRepo)
	if err := f.run(t, "", f.dir, "--name", "test-cluster", "--repository", sshRepo, "--non-interactive"); err != nil {
		t.Fatal(err)
	}
	if git(t, f.dir, "remote", "get-url", "origin") != httpsRepo || git(t, f.dir, "branch", "--show-current") != "main" {
		t.Fatal("unexpected origin or branch")
	}
	files, err := intent.ReadFiles(filepath.Join(f.dir, intent.RootFile))
	if err != nil {
		t.Fatal(err)
	}
	c, err := files.Draft()
	if err != nil {
		t.Fatal(err)
	}
	if c.Cluster.Name != "test-cluster" || c.GitOps == nil || c.GitOps.Repository != sshRepo || !c.GitOps.SingleBranch() {
		t.Fatal("origin missing from template")
	}
	if git(t, f.dir, "ls-files") != "cluster.yaml" {
		t.Fatal("unexpected application or example files")
	}
	f.assertOffline(t)
}

func TestNoPushStillConfiguresMain(t *testing.T) {
	f := fresh(t)
	git(t, f.root, "init", "--bare", "-b", "main", f.remote)
	if err := f.run(t, "", f.dir, "--repository", httpsRepo, "--non-interactive", "--no-push"); err != nil {
		t.Fatal(err)
	}
	f.assertOffline(t)
	if git(t, f.dir, "config", "--local", "branch.main.remote") != "origin" || git(t, f.dir, "config", "--local", "branch.main.merge") != "refs/heads/main" {
		t.Fatal("missing upstream")
	}
	if got := git(t, f.dir, "for-each-ref", "refs/remotes/"); got != "" {
		t.Fatal("fabricated a remote ref")
	}
	git(t, f.dir, "remote", "set-url", "origin", f.remote)
	git(t, f.dir, "-c", "push.default=simple", "-c", "push.autoSetupRemote=false", "push")
	if git(t, f.remote, "rev-parse", "main") != git(t, f.dir, "rev-parse", "HEAD") || git(t, f.dir, "rev-parse", "@{upstream}") != git(t, f.dir, "rev-parse", "HEAD") {
		t.Fatal("plain git push does not advance the configured upstream")
	}
}

func TestExplicitInitialPush(t *testing.T) {
	f := fresh(t)
	git(t, f.root, "init", "--bare", "-b", "main", f.remote)
	if err := f.run(t, "", f.dir, "--repository", httpsRepo, "--non-interactive", "--push"); err != nil {
		t.Fatal(err)
	}
	head := git(t, f.dir, "rev-parse", "HEAD")
	if head != git(t, f.remote, "rev-parse", "main") || git(t, f.dir, "rev-parse", "@{upstream}") != head {
		t.Fatal("publish verification mismatch")
	}
	if git(t, f.remote, "for-each-ref", "--format=%(refname)") != "refs/heads/main" {
		t.Fatal("unexpected published refs")
	}
	other := filepath.Join(f.root, "other")
	if err := f.run(t, "", "--non-interactive", "--push", "--repository", httpsRepo, other); err == nil {
		t.Fatal("published to occupied remote")
	}
	if git(t, f.remote, "rev-parse", "main") != head {
		t.Fatal("remote history changed")
	}
	if _, err := os.Lstat(filepath.Join(other, intent.RootFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created instance for occupied remote")
	}
}

func TestRefuseNonEmptyOrAmbiguous(t *testing.T) {
	cases := map[string]func(*testing.T, *fixture){
		"hidden-file": func(t *testing.T, f *fixture) {
			if err := os.MkdirAll(filepath.Join(f.dir, ".hidden"), 0700); err != nil {
				t.Fatal(err)
			}
		},
		"symlink": func(t *testing.T, f *fixture) {
			if err := os.Symlink(f.root, f.dir); err != nil {
				t.Fatal(err)
			}
		},
		"history": func(t *testing.T, f *fixture) {
			git(t, f.root, "init", f.dir)
			git(t, f.dir, "commit", "--allow-empty", "-m", "first")
		},
		"staged-file": func(t *testing.T, f *fixture) {
			git(t, f.root, "init", f.dir)
			path := filepath.Join(f.dir, "staged")
			if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			git(t, f.dir, "add", "staged")
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		},
		"origin-mismatch": func(t *testing.T, f *fixture) {
			git(t, f.root, "init", f.dir)
			git(t, f.dir, "remote", "add", "origin", "ssh://git@git.example.org/team/other.git")
		},
		"different-push-url": func(t *testing.T, f *fixture) {
			git(t, f.root, "init", f.dir)
			git(t, f.dir, "remote", "add", "origin", httpsRepo)
			git(t, f.dir, "remote", "set-url", "--push", "origin", "ssh://git@git.example.org/team/other.git")
		},
		"active-merge": func(t *testing.T, f *fixture) {
			git(t, f.root, "init", f.dir)
			if err := os.WriteFile(filepath.Join(f.dir, ".git", "MERGE_HEAD"), nil, 0600); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			f := fresh(t)
			prepare(t, f)
			if err := f.run(t, "", "--non-interactive", f.dir, "--repository", httpsRepo); err == nil {
				t.Fatal("expected blocked initialization")
			}
			f.assertOffline(t)
			if _, err := os.Stat(filepath.Join(f.dir, intent.RootFile)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("wrote to an existing checkout")
			}
		})
	}
}
func TestNoCredentialEcho(t *testing.T) {
	f := fresh(t)
	for _, url := range []string{"https://user:DO-NOT-PRINT@git.example.org/team/lab.git", "ssh://git@git.example.org/team/lab.git?token=DO-NOT-PRINT", "ssh://DO-NOT-PRINT@git.example.org/team/lab.git", "git@git.example.org:team/../DO-NOT-PRINT.git", "file:///tmp/DO-NOT-PRINT.git"} {
		err := f.run(t, "", f.dir, "--name", "lab", "--repository", url)
		if err == nil || strings.Contains(err.Error()+f.diagnostics.String()+f.out.String(), "DO-NOT-PRINT") {
			t.Fatal("leaked or accepted an unsafe URL")
		}
		f.assertOffline(t)
	}
}

func TestInteractiveYAMLOnly(t *testing.T) {
	f := fresh(t)
	t.Setenv("CHOMAGE_RECOVERY_IDENTITY", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(f.root, "operator"))
	err := f.run(t, "https://github.com/example/workshop.git\ny\n", f.dir, "--recovery", "key", "--dashboard-writer", "--no-push")
	if err != nil {
		t.Fatal(err)
	}
	f.assertOffline(t)
	notes := f.reviewed(t, "Commit locally on main?")
	if files := git(t, f.dir, "ls-files"); files != "cluster.yaml\nkeys.yaml" {
		t.Fatal(files)
	}
	if _, err := os.Lstat(filepath.Join(f.root, "operator/chomage/workshop")); !os.IsNotExist(err) {
		t.Fatal("wrote an operational profile")
	}
	docs, err := intent.ReadFiles(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	ring, err := docs.Keys()
	if err != nil || ring == nil || ring["talos-ca"].Encrypted == "" || ring["kubernetes-ca"].Encrypted == "" {
		t.Fatal("missing keys", err)
	}
	for _, role := range []string{"machine", "publisher", "flux", "dashboard"} {
		key := ring[role].PublicKey
		if key == "" {
			t.Fatal("missing SSH role")
		}
		if !strings.Contains(notes, key) {
			t.Fatal("missing role instructions")
		}
	}
	if privateMarker(f.out.Bytes()) || privateMarker(docs[intent.KeysFile]) {
		t.Fatal("printed or stored private material")
	}
}

func TestRefuseUnprotectedDashboard(t *testing.T) {
	for _, extra := range [][]string{{"--recovery", "key"}, {"--repository", httpsRepo}} {
		f := fresh(t)
		args := append([]string{f.dir, "--non-interactive", "--dashboard-writer"}, extra...)
		if err := f.run(t, "", args...); err == nil {
			t.Fatal("unprotected dashboard")
		}
		f.assertOffline(t)
	}
}
func TestPromptCancellationAndConflicts(t *testing.T) {
	f := fresh(t)
	for _, args := range [][]string{
		{}, {"--name", "Invalid"}, {"--name", "test", "--recovery", "bogus", "--non-interactive"},
		{"--push", "--no-push"}, {"--non-interactive", "--push"}, {"--unknown"},
		{"--name", "lab", "--recovery", "none", "--repository", httpsRepo}, {"extra"},
	} {
		if err := f.run(t, "", append(args, f.dir)...); err == nil {
			t.Fatal("accepted invalid or incomplete inputs")
		}
	}
	if err := f.run(t, "", "--help"); err != nil || !strings.Contains(f.out.String(), "--repository") {
		t.Fatal("help unavailable")
	}
	if _, err := os.Stat(f.dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created a target with incomplete inputs")
	}
	f.assertOffline(t)
}

func TestCurrentDirAndExplicitNoPush(t *testing.T) {
	for _, option := range []string{"--no-push", "--push=false"} {
		t.Run(option, func(t *testing.T) {
			f := fresh(t)
			if err := os.Mkdir(f.dir, 0700); err != nil {
				t.Fatal(err)
			}
			t.Chdir(f.dir)
			if err := f.run(t, "y\n", "--name", "null", "--repository", httpsRepo, "--recovery", "none", option); err != nil {
				t.Fatal(err)
			}
			f.reviewed(t, "Commit locally on main?")
			if f.diagnostics.Len() != 0 {
				t.Fatal("unexpected interactive question")
			}
			files, err := intent.ReadFiles(intent.RootFile)
			if err != nil {
				t.Fatal(err)
			}
			draft, err := files.Draft()
			if err != nil || draft.Cluster.Name != "null" {
				t.Fatal("valid DNS label must stay a string")
			}
			f.assertOffline(t)
		})
	}
}

func TestReviewLeavesEmptyCloneUntouched(t *testing.T) {
	f := fresh(t)
	git(t, f.root, "init", "-b", "legacy", f.dir)
	git(t, f.dir, "remote", "add", "origin", httpsRepo)
	original := git(t, f.dir, "config", "--local", "--list")
	objects := git(t, f.dir, "count-objects")
	for _, answer := range []string{"", "\n", "no\n", "y", "yes", "publish\n"} {
		f.out.Reset()
		err := f.run(t, answer, f.dir, "--name", "workshop", "--recovery", "none", "--operator-git", "--push")
		if !errors.Is(err, review.ErrDeclined) || !strings.Contains(f.out.String(), "Commit and push main to "+httpsRepo+"? [y/N]") {
			t.Fatal("expected a declined review", err)
		}
		if cloned, err := destination(f.dir); !cloned || err != nil ||
			git(t, f.dir, "config", "--local", "--list") != original ||
			git(t, f.dir, "symbolic-ref", "HEAD") != "refs/heads/legacy" ||
			git(t, f.dir, "count-objects") != objects ||
			git(t, f.dir, "ls-files", "--stage") != "" || git(t, f.dir, "for-each-ref") != "" {
			t.Fatal("declining the review changed the empty clone")
		}
		f.assertOffline(t)
	}
}

func TestReviewUsesClonedObjectFormat(t *testing.T) {
	f := fresh(t)
	git(t, f.root, "init", "--object-format=sha256", "-b", "legacy", f.dir)
	if err := f.run(t, "y\n", f.dir, "--name", "workshop", "--recovery", "none", "--repository", httpsRepo, "--no-push"); err != nil {
		t.Fatal(err)
	}
	f.reviewed(t, "Commit locally on main?")
	f.assertOffline(t)
}

type duringReview func()

func (edit duringReview) Read(p []byte) (int, error) {
	edit()
	return copy(p, "yes\n"), io.EOF
}

func TestReviewCannotConsumeConcurrentStaging(t *testing.T) {
	f := fresh(t)
	git(t, f.root, "init", "-b", "legacy", f.dir)
	input := duringReview(func() {
		if !strings.Contains(f.out.String(), "[y/N]") {
			t.Fatal("asked before displaying the review")
		}
		path := filepath.Join(f.dir, "other")
		if err := os.WriteFile(path, []byte("preserve"), 0600); err != nil {
			t.Fatal(err)
		}
		git(t, f.dir, "add", "other")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	})
	args := []string{f.dir, "--name", "workshop", "--repository", httpsRepo, "--recovery", "none", "--push"}
	if err := Initialize(t.Context(), args, input, &f.out, &f.diagnostics); err == nil ||
		git(t, f.dir, "show", ":other") != "preserve" || git(t, f.dir, "ls-files") != "other" ||
		git(t, f.dir, "for-each-ref") != "" || git(t, f.dir, "symbolic-ref", "HEAD") != "refs/heads/legacy" {
		t.Fatal("failed to preserve concurrent staging", err)
	}
	f.assertOffline(t)
}

func TestIgnoreForeignGitContext(t *testing.T) {
	f := fresh(t)
	foreign := filepath.Join(f.root, "foreign")
	git(t, f.root, "init", "-b", "other", foreign)
	t.Run("with-env", func(t *testing.T) {
		t.Setenv("GIT_DIR", filepath.Join(foreign, ".git"))
		t.Setenv("GIT_WORK_TREE", foreign)
		t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))
		if err := f.run(t, "", "--non-interactive", f.dir); err != nil {
			t.Fatal(err)
		}
	})
	if git(t, foreign, "for-each-ref") != "" || git(t, foreign, "status", "--short") != "" || git(t, foreign, "branch", "--show-current") != "other" {
		t.Fatal("changed the parent checkout")
	}
	f.assertOffline(t)
}
